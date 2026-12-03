package services

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"myapp/internal/database"
	"myapp/internal/repository"
)

// TestModerationFlow walks through what App Review checks: a comment is
// reported, its author blocked (gone from the blocker's view at once), chat
// refused while blocked, and an admin removes the content and suspends the
// author. Needs TEST_DATABASE_URL:
//
//	TEST_DATABASE_URL=postgres://… go test ./internal/services -run ModerationFlow -v
func TestModerationFlow(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping moderation flow test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := database.MigrateUp(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	scan := func(dest any, sql string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(dest); err != nil {
			t.Fatalf("scan: %v\n%s", err, sql)
		}
	}

	tag := uuid.NewString()[:8]
	var country uuid.UUID
	if err := pool.QueryRow(ctx, `select id from core.countries order by created_at limit 1`).Scan(&country); err != nil {
		// An empty database: add a country for this test only.
		scan(&country, `insert into core.countries (iso_code, name, default_currency, default_timezone)
			values ($1, 'Testland', 'USD', 'UTC') returning id`, "Z"+tag[:1])
		t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `delete from core.countries where id = $1`, country) })
	}
	var viewer, commenter, seller, shop, product, reel, admin uuid.UUID
	scan(&viewer, `insert into customer.customers (country_id, email, password_hash, display_name)
		values ($1, $2, 'x', 'Viewer Vee') returning id`, country, "viewer-"+tag+"@example.test")
	scan(&commenter, `insert into customer.customers (country_id, email, password_hash, display_name)
		values ($1, $2, 'x', 'Rude Rob') returning id`, country, "rude-"+tag+"@example.test")
	scan(&seller, `insert into seller.sellers (country_id, legal_name, trading_name, email, password_hash)
		values ($1, 'Mod Test Seller', 'Mod Test Gifts', $2, 'x') returning id`, country, "seller-"+tag+"@seller.test")
	scan(&shop, `insert into seller.shops (seller_id, country_id, name, slug, status)
		values ($1, $2, 'Mod Test Gifts', $3, 'active') returning id`, seller, country, "mod-"+tag)
	scan(&product, `insert into seller.products (shop_id, name, slug, price_amount, currency, status)
		values ($1, 'Test Bouquet', 'bouquet', 5000, 'USD', 'published') returning id`, shop)
	scan(&reel, `insert into seller.reels (seller_id, shop_id, product_id, caption, status, visibility, published_at)
		values ($1, $2, $3, 'Fresh flowers', 'published', 'public', now()) returning id`, seller, shop, product)
	scan(&admin, `insert into admin.admin_users (email, password_hash, display_name)
		values ($1, 'x', 'Mod Test Admin') returning id`, "admin-"+tag+"@example.test")

	t.Cleanup(func() {
		c := context.Background()
		_, _ = pool.Exec(c, `delete from moderation.reports where reporter_id = any($1)`, []uuid.UUID{viewer, commenter, seller})
		_, _ = pool.Exec(c, `delete from moderation.blocks where blocker_id = any($1)`, []uuid.UUID{viewer, commenter, seller})
		_, _ = pool.Exec(c, `delete from messaging.conversations where created_by_user_id = any($1)`, []uuid.UUID{viewer, seller})
		_, _ = pool.Exec(c, `delete from core.email_outbox where to_email = $1`, "admin-"+tag+"@example.test")
		_, _ = pool.Exec(c, `delete from seller.sellers where id = $1`, seller)
		_, _ = pool.Exec(c, `delete from social.reel_comments where customer_id = any($1)`, []uuid.UUID{viewer, commenter})
		_, _ = pool.Exec(c, `delete from customer.customers where id = any($1)`, []uuid.UUID{viewer, commenter})
		_, _ = pool.Exec(c, `delete from admin.admin_users where id = $1`, admin)
	})

	modRepo := repository.NewModerationRepository(pool)
	emails := NewEmailService(repository.NewEmailRepository(pool), nil, "https://example.test")
	mod := NewModerationService(modRepo, emails, "https://example.test")
	socialRepo := repository.NewReelSocialRepository(pool)
	social := NewReelSocialService(socialRepo)
	reelRepo := repository.NewReelRepository(pool)

	asCommenter := SocialActor{CustomerID: commenter.String()}
	viewerActor := ModerationActor{Type: "customer", ID: viewer}
	sellerActor := ModerationActor{Type: "seller", ID: seller}

	// Guests must sign in to comment; offensive words are refused.
	if _, err := social.CreateComment(ctx, reel.String(), SocialActor{GuestToken: uuid.NewString()}, CommentInput{Body: "hi"}); !errors.Is(err, ErrSignInToComment) {
		t.Fatalf("guest comment: want ErrSignInToComment, got %v", err)
	}
	if _, err := social.CreateComment(ctx, reel.String(), asCommenter, CommentInput{Body: "what a load of sh1t"}); !errors.Is(err, ErrObjectionableContent) {
		t.Fatalf("rude comment: want ErrObjectionableContent, got %v", err)
	}
	comment, err := social.CreateComment(ctx, reel.String(), asCommenter, CommentInput{Body: "You are all idiots"})
	if err != nil {
		t.Fatalf("create comment: %v", err)
	}

	countFor := func(viewerID string) int {
		t.Helper()
		list, err := social.ListComments(ctx, reel.String(), "", 50, viewerID)
		if err != nil {
			t.Fatalf("list comments: %v", err)
		}
		return len(list.Items)
	}
	if n := countFor(viewer.String()); n != 1 {
		t.Fatalf("before block the viewer sees %d comments, want 1", n)
	}

	// Report it. A second report from the same person is the same report.
	first, err := mod.Report(ctx, viewerActor, ReportInput{TargetType: "reel_comment", TargetID: comment.ID.String(), Reason: "harassment"})
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	again, err := mod.Report(ctx, viewerActor, ReportInput{TargetType: "reel_comment", TargetID: comment.ID.String(), Reason: "spam"})
	if err != nil || again.ID != first.ID {
		t.Fatalf("repeat report: id %v vs %v, err %v", again.ID, first.ID, err)
	}
	if _, err := mod.Report(ctx, ModerationActor{Type: "customer", ID: commenter}, ReportInput{TargetType: "reel_comment", TargetID: comment.ID.String(), Reason: "spam"}); !errors.Is(err, ErrReportOwnContent) {
		t.Fatalf("own content: want ErrReportOwnContent, got %v", err)
	}
	var alerts int
	scan(&alerts, `select count(*) from core.email_outbox where kind = 'moderation_alert' and to_email = $1`, "admin-"+tag+"@example.test")
	if alerts != 1 {
		t.Fatalf("admin alerts after one report: %d, want 1", alerts)
	}

	// Block the commenter: their comment leaves the viewer's list at once,
	// in the comment sheet and in the feed preview, but not for others.
	block, err := mod.Block(ctx, viewerActor, BlockInput{TargetType: "reel_comment", TargetID: comment.ID.String()})
	if err != nil {
		t.Fatalf("block commenter: %v", err)
	}
	if block.DisplayName != "Rude Rob" || block.BlockedType != "customer" {
		t.Fatalf("block shows %q (%s)", block.DisplayName, block.BlockedType)
	}
	if n := countFor(viewer.String()); n != 0 {
		t.Fatalf("after block the viewer sees %d comments, want 0", n)
	}
	if n := countFor(""); n != 1 {
		t.Fatalf("a guest sees %d comments, want 1", n)
	}
	previews, err := socialRepo.ListVisibleCommentsForReels(ctx, []string{reel.String()}, &viewer)
	if err != nil || len(previews[reel]) != 0 {
		t.Fatalf("feed preview after block: %d comments, err %v", len(previews[reel]), err)
	}

	// Block the seller from their product: their reels and shop disappear,
	// and a chat cannot be started.
	if _, err := mod.Block(ctx, viewerActor, BlockInput{TargetType: "product", TargetID: product.String(), Reason: strPtr("scam")}); err != nil {
		t.Fatalf("block seller: %v", err)
	}
	feed, err := reelRepo.ListPublicFeed(ctx, repository.ReelFeedQuery{ShopID: shop.String(), Limit: 10, Viewer: &viewer})
	if err != nil || len(feed) != 0 {
		t.Fatalf("feed after blocking the seller: %d reels, err %v", len(feed), err)
	}
	feed, err = reelRepo.ListPublicFeed(ctx, repository.ReelFeedQuery{ShopID: shop.String(), Limit: 10})
	if err != nil || len(feed) != 1 {
		t.Fatalf("feed for a guest: %d reels, err %v", len(feed), err)
	}
	market := NewMarketplaceService(repository.NewSellerRepository(pool), repository.NewProductRepository(pool))
	market.UseBlocks(mod)
	shops, err := market.ListActiveShops(ctx, viewer.String())
	if err != nil {
		t.Fatalf("shops: %v", err)
	}
	for _, s := range shops {
		if s.ID == shop {
			t.Fatal("blocked seller's shop is still listed for the viewer")
		}
	}
	blocks, err := mod.ListBlocks(ctx, viewerActor)
	if err != nil || len(blocks) != 2 {
		t.Fatalf("blocks: %d, err %v", len(blocks), err)
	}
	var sellerBlock uuid.UUID
	for _, b := range blocks {
		if b.BlockedType == "seller" {
			sellerBlock = b.ID
			if len(b.ShopIDs) != 1 || b.ShopIDs[0] != shop || b.DisplayName != "Mod Test Gifts" {
				t.Fatalf("seller block: %+v", b)
			}
		}
	}

	msgRepo := repository.NewMessagingRepository(pool)
	chat := NewMessagingService(msgRepo, repository.NewOrderRepository(pool), repository.NewCustomerRepository(pool),
		repository.NewSellerRepository(pool), repository.NewAdminRepository(pool), nil, "")
	chat.UseBlocks(mod)
	productID := product.String()
	hello := "Hi, can you deliver on Friday?"
	if _, err := chat.Start(ctx, viewer.String(), "customer", StartConversationInput{Type: "product_inquiry", ProductID: &productID, Body: &hello}); !errors.Is(err, ErrChatBlocked) {
		t.Fatalf("chat with blocked seller: want ErrChatBlocked, got %v", err)
	}

	// Unblock, chat, then the seller blocks the customer from a message.
	if err := mod.Unblock(ctx, viewerActor, sellerBlock.String()); err != nil {
		t.Fatalf("unblock: %v", err)
	}
	conv, err := chat.Start(ctx, viewer.String(), "customer", StartConversationInput{Type: "product_inquiry", ProductID: &productID, Body: &hello})
	if err != nil {
		t.Fatalf("start chat after unblock: %v", err)
	}
	if _, err := chat.SendMessage(ctx, viewer.String(), "customer", conv.ID.String(), SendMessageInput{Body: "f u c k you"}); !errors.Is(err, ErrObjectionableContent) {
		t.Fatalf("rude message: want ErrObjectionableContent, got %v", err)
	}
	msg, err := chat.SendMessage(ctx, viewer.String(), "customer", conv.ID.String(), SendMessageInput{Body: "Hello again"})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if _, err := mod.Block(ctx, sellerActor, BlockInput{TargetType: "message", TargetID: msg.ID.String()}); err != nil {
		t.Fatalf("seller blocks customer: %v", err)
	}
	if _, err := chat.SendMessage(ctx, viewer.String(), "customer", conv.ID.String(), SendMessageInput{Body: "Are you there?"}); !errors.Is(err, ErrChatBlocked) {
		t.Fatalf("message after being blocked: want ErrChatBlocked, got %v", err)
	}
	sellerInbox, err := chat.List(ctx, seller.String(), "seller")
	if err != nil {
		t.Fatalf("seller inbox: %v", err)
	}
	for _, c := range sellerInbox {
		if c.ID == conv.ID {
			t.Fatal("the blocked customer's chat is still in the seller's inbox")
		}
	}
	// Someone outside the chat cannot report its messages.
	if _, err := mod.Report(ctx, ModerationActor{Type: "customer", ID: commenter}, ReportInput{TargetType: "message", TargetID: msg.ID.String(), Reason: "spam"}); !errors.Is(err, ErrReportTargetNotFound) {
		t.Fatalf("outsider report: want ErrReportTargetNotFound, got %v", err)
	}

	// The public review query runs with the block and suspension filters.
	if _, err := repository.NewProductReviewRepository(pool).List(ctx, repository.ProductReviewListQuery{
		ProductID: productID, Status: "published", Limit: 10, Public: true, Viewer: &viewer,
	}); err != nil {
		t.Fatalf("public reviews query: %v", err)
	}

	// The admin queue: the comment report, decided with remove + suspend.
	list, err := mod.ListReports(ctx, "open", "", 100)
	if err != nil {
		t.Fatalf("list reports: %v", err)
	}
	if list.OpenCount < 3 {
		t.Fatalf("open reports: %d, want at least 3", list.OpenCount)
	}
	details, err := mod.GetReport(ctx, first.ID.String())
	if err != nil {
		t.Fatalf("get report: %v", err)
	}
	if !details.CanRemove || !details.CanSuspend || details.ReportedUserName == nil || *details.ReportedUserName != "Rude Rob" {
		t.Fatalf("report details: remove %v suspend %v name %v", details.CanRemove, details.CanSuspend, details.ReportedUserName)
	}
	// The viewer had already reported the comment, so their block of its
	// author added no second report from them.
	if details.OpenReportsOnTarget != 1 {
		t.Fatalf("open reports on the comment: %d, want 1", details.OpenReportsOnTarget)
	}
	note := "Abusive comment"
	decided, err := mod.ResolveReport(ctx, admin.String(), first.ID.String(), ResolveReportInput{Action: "remove", SuspendUser: true, Note: &note})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if decided.Status != "actioned" || !decided.RemovedContent || !decided.SuspendedUser || decided.OpenReportsOnTarget != 0 {
		t.Fatalf("decision: %+v", decided.ModerationReport)
	}
	var commentStatus, customerStatus string
	scan(&commentStatus, `select status from social.reel_comments where id = $1`, comment.ID)
	scan(&customerStatus, `select status from customer.customers where id = $1`, commenter)
	if commentStatus != "hidden" || customerStatus != "suspended" {
		t.Fatalf("after decision: comment %s, customer %s", commentStatus, customerStatus)
	}
	if n := countFor(""); n != 0 {
		t.Fatalf("removed comment still public: %d", n)
	}
	after, err := repository.NewSessionRepository(pool).SessionsValidAfter(ctx, "customer", commenter.String())
	if err != nil || time.Since(after) > time.Minute {
		t.Fatalf("suspended customer's sessions not ended: %v, err %v", after, err)
	}
	if err := mod.SetCustomerStatus(ctx, commenter.String(), "active"); err != nil {
		t.Fatalf("reinstate: %v", err)
	}

	// Removing a product takes it out of 'published' for good.
	if changed, err := modRepo.RemoveContent(ctx, "product", product); err != nil || !changed {
		t.Fatalf("remove product: %v %v", changed, err)
	}
	var productStatus string
	scan(&productStatus, `select status from seller.products where id = $1`, product)
	if productStatus != "removed" {
		t.Fatalf("product status %s, want removed", productStatus)
	}
	if changed, err := modRepo.RemoveContent(ctx, "reel", reel); err != nil || !changed {
		t.Fatalf("remove reel: %v %v", changed, err)
	}
}

func strPtr(s string) *string { return &s }
