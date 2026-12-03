package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"myapp/internal/models"
)

var (
	ErrModerationTargetNotFound = errors.New("moderation target not found")
	ErrReportNotFound           = errors.New("report not found")
	ErrBlockNotFound            = errors.New("block not found")
	ErrNothingToRemove          = errors.New("nothing to remove")
	ErrNoAccountToSuspend       = errors.New("no account to suspend")
)

// ModerationRepository stores reports and blocks (schema moderation) and
// carries out the team's decisions on the content they point at.
type ModerationRepository struct {
	db *pgxpool.Pool
}

func NewModerationRepository(db *pgxpool.Pool) *ModerationRepository {
	return &ModerationRepository{db: db}
}

// ModerationTarget is one piece of reportable content and who posted it.
type ModerationTarget struct {
	Type string
	ID   uuid.UUID
	// OwnerType is customer, seller, guest or admin; empty when unknown.
	OwnerType string
	OwnerID   string
	// OwnerLabel is the name the public sees: an anonymous author's nickname,
	// never their real name.
	OwnerLabel string
	Content    string
	Status     string

	ProductID      *uuid.UUID
	ShopID         *uuid.UUID
	ReelID         *uuid.UUID
	ConversationID *uuid.UUID
}

func nonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

// Target loads the content a report or block points at.
func (r *ModerationRepository) Target(ctx context.Context, targetType string, id uuid.UUID) (*ModerationTarget, error) {
	t := &ModerationTarget{Type: targetType, ID: id}
	var err error
	switch targetType {
	case "reel_comment":
		var customerID *uuid.UUID
		var guestToken *string
		var anonymous bool
		var nickname, customerName string
		var reelID uuid.UUID
		err = r.db.QueryRow(ctx, `
			select c.customer_id, c.guest_token, c.is_anonymous, coalesce(c.display_name, ''),
			       coalesce(cu.display_name, ''), c.body, c.status, c.reel_id
			from social.reel_comments c
			left join customer.customers cu on cu.id = c.customer_id
			where c.id = $1`, id,
		).Scan(&customerID, &guestToken, &anonymous, &nickname, &customerName, &t.Content, &t.Status, &reelID)
		if err == nil {
			t.ReelID = &reelID
			switch {
			case customerID != nil:
				t.OwnerType, t.OwnerID = "customer", customerID.String()
			case guestToken != nil:
				t.OwnerType, t.OwnerID = "guest", *guestToken
			}
			if anonymous || customerID == nil {
				t.OwnerLabel = nonEmpty(nickname, "Anonymous")
			} else {
				t.OwnerLabel = nonEmpty(customerName, nickname, "Customer")
			}
		}
	case "review":
		var customerID, productID, shopID uuid.UUID
		var anonymous bool
		var customerName, title, body, reply string
		err = r.db.QueryRow(ctx, `
			select r.customer_id, r.is_anonymous, coalesce(cu.display_name, ''),
			       coalesce(r.title, ''), coalesce(r.body, ''), coalesce(r.seller_reply, ''),
			       r.status, r.product_id, r.shop_id
			from marketplace.product_reviews r
			left join customer.customers cu on cu.id = r.customer_id
			where r.id = $1`, id,
		).Scan(&customerID, &anonymous, &customerName, &title, &body, &reply, &t.Status, &productID, &shopID)
		if err == nil {
			t.OwnerType, t.OwnerID = "customer", customerID.String()
			t.OwnerLabel = "Anonymous"
			if !anonymous {
				t.OwnerLabel = nonEmpty(customerName, "Customer")
			}
			parts := []string{}
			if title != "" {
				parts = append(parts, title)
			}
			if body != "" {
				parts = append(parts, body)
			}
			if reply != "" {
				parts = append(parts, "Seller reply: "+reply)
			}
			t.Content = strings.Join(parts, "\n\n")
			t.ProductID, t.ShopID = &productID, &shopID
		}
	case "reel":
		var sellerID, shopID uuid.UUID
		var productID *uuid.UUID
		var shopName string
		err = r.db.QueryRow(ctx, `
			select r.seller_id, coalesce(r.caption, ''), r.status, r.shop_id, r.product_id, s.name
			from seller.reels r
			inner join seller.shops s on s.id = r.shop_id
			where r.id = $1`, id,
		).Scan(&sellerID, &t.Content, &t.Status, &shopID, &productID, &shopName)
		if err == nil {
			t.OwnerType, t.OwnerID, t.OwnerLabel = "seller", sellerID.String(), shopName
			t.ShopID, t.ProductID, t.ReelID = &shopID, productID, &id
		}
	case "product":
		var sellerID, shopID uuid.UUID
		var name, description, shopName string
		err = r.db.QueryRow(ctx, `
			select s.seller_id, p.name, coalesce(p.description, ''), p.status, p.shop_id, s.name
			from seller.products p
			inner join seller.shops s on s.id = p.shop_id
			where p.id = $1`, id,
		).Scan(&sellerID, &name, &description, &t.Status, &shopID, &shopName)
		if err == nil {
			t.OwnerType, t.OwnerID, t.OwnerLabel = "seller", sellerID.String(), shopName
			t.Content = strings.TrimSpace(name + "\n\n" + description)
			t.ShopID, t.ProductID = &shopID, &id
		}
	case "shop":
		var sellerID uuid.UUID
		var name, description string
		err = r.db.QueryRow(ctx, `
			select s.seller_id, s.name, coalesce(s.description, ''), s.status
			from seller.shops s
			where s.id = $1`, id,
		).Scan(&sellerID, &name, &description, &t.Status)
		if err == nil {
			t.OwnerType, t.OwnerID, t.OwnerLabel = "seller", sellerID.String(), name
			t.Content = strings.TrimSpace(name + "\n\n" + description)
			t.ShopID = &id
		}
	case "message":
		var senderID, conversationID uuid.UUID
		var role, name string
		err = r.db.QueryRow(ctx, `
			select m.sender_user_id, coalesce(p.role, ''), m.body,
			       case when m.deleted_at is null then 'visible' else 'removed' end,
			       m.conversation_id,
			       coalesce(case p.role
			           when 'customer' then nullif(btrim(cu.display_name), '')
			           when 'seller'   then coalesce(nullif(btrim(se.trading_name), ''), se.legal_name)
			           when 'admin'    then 'SendAGift support'
			       end, '')
			from messaging.messages m
			left join messaging.conversation_participants p
			       on p.conversation_id = m.conversation_id and p.user_id = m.sender_user_id
			left join customer.customers cu on p.role = 'customer' and cu.id = m.sender_user_id
			left join seller.sellers se     on p.role = 'seller'   and se.id = m.sender_user_id
			where m.id = $1`, id,
		).Scan(&senderID, &role, &t.Content, &t.Status, &conversationID, &name)
		if err == nil {
			t.OwnerType, t.OwnerID = role, senderID.String()
			t.OwnerLabel = nonEmpty(name, "Customer")
			t.ConversationID = &conversationID
		}
	default:
		return nil, ErrModerationTargetNotFound
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrModerationTargetNotFound
	}
	if err != nil {
		return nil, err
	}
	return t, nil
}

// IsParticipant reports whether someone belongs to a conversation, so only
// the people in a chat can report or block from its messages.
func (r *ModerationRepository) IsParticipant(ctx context.Context, conversationID uuid.UUID, userID uuid.UUID, role string) (bool, error) {
	var ok bool
	err := r.db.QueryRow(ctx, `
		select exists(
		    select 1 from messaging.conversation_participants
		    where conversation_id = $1 and user_id = $2 and role = $3)`,
		conversationID, userID, role).Scan(&ok)
	return ok, err
}

// ── Reports ─────────────────────────────────────────────────────────────

const reportSelectCols = `
	r.id, r.reporter_type, r.reporter_id, r.target_type, r.target_id,
	r.reported_user_type, r.reported_user_id, r.reason, r.details, r.content_snapshot,
	r.source, r.status, r.removed_content, r.suspended_user, r.resolution_note,
	r.resolved_by, r.resolved_at, r.created_at,
	case r.reporter_type
	    when 'customer' then (select nullif(btrim(display_name), '') from customer.customers where id = r.reporter_id)
	    when 'seller'   then (select coalesce(nullif(btrim(trading_name), ''), legal_name) from seller.sellers where id = r.reporter_id)
	end,
	case r.reported_user_type
	    when 'customer' then (select nullif(btrim(display_name), '') from customer.customers where id::text = r.reported_user_id)
	    when 'seller'   then (select coalesce(nullif(btrim(trading_name), ''), legal_name) from seller.sellers where id::text = r.reported_user_id)
	    when 'guest'    then 'Guest (not signed in)'
	end,
	case r.reported_user_type
	    when 'customer' then (select status from customer.customers where id::text = r.reported_user_id)
	    when 'seller'   then (select status from seller.sellers where id::text = r.reported_user_id)
	end`

func scanReport(row pgx.Row, rep *models.ModerationReport) error {
	return row.Scan(
		&rep.ID, &rep.ReporterType, &rep.ReporterID, &rep.TargetType, &rep.TargetID,
		&rep.ReportedUserType, &rep.ReportedUserID, &rep.Reason, &rep.Details, &rep.ContentSnapshot,
		&rep.Source, &rep.Status, &rep.RemovedContent, &rep.SuspendedUser, &rep.ResolutionNote,
		&rep.ResolvedBy, &rep.ResolvedAt, &rep.CreatedAt,
		&rep.ReporterName, &rep.ReportedUserName, &rep.ReportedUserStatus,
	)
}

// CreateReport files a report. When the same person already has an open
// report on the same content, that one is returned and created is false.
func (r *ModerationRepository) CreateReport(ctx context.Context, rep *models.ModerationReport) (created bool, err error) {
	err = r.db.QueryRow(ctx, `
		insert into moderation.reports (
		    reporter_type, reporter_id, target_type, target_id,
		    reported_user_type, reported_user_id, reason, details, content_snapshot, source)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		on conflict (reporter_type, reporter_id, target_type, target_id) where status = 'open'
		do nothing
		returning id, status, created_at`,
		rep.ReporterType, rep.ReporterID, rep.TargetType, rep.TargetID,
		rep.ReportedUserType, rep.ReportedUserID, rep.Reason, rep.Details, rep.ContentSnapshot, rep.Source,
	).Scan(&rep.ID, &rep.Status, &rep.CreatedAt)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	err = r.db.QueryRow(ctx, `
		select id, status, created_at from moderation.reports
		where reporter_type = $1 and reporter_id = $2 and target_type = $3 and target_id = $4
		  and status = 'open'`,
		rep.ReporterType, rep.ReporterID, rep.TargetType, rep.TargetID,
	).Scan(&rep.ID, &rep.Status, &rep.CreatedAt)
	return false, err
}

// ReportListQuery pages the admin queue. Open reports come oldest first, so
// the one closest to the 24-hour limit is on top; the rest newest first.
type ReportListQuery struct {
	Status          string // open | actioned | dismissed | "" for all
	Limit           int
	CursorCreatedAt *time.Time
	CursorID        *uuid.UUID
}

// ListReports returns a page of reports.
func (r *ModerationRepository) ListReports(ctx context.Context, q ReportListQuery) ([]models.ModerationReport, error) {
	order, cmp := "desc", "<"
	if q.Status == "open" {
		order, cmp = "asc", ">"
	}
	rows, err := r.db.Query(ctx, `
		select `+reportSelectCols+`
		from moderation.reports r
		where ($1 = '' or r.status = $1)
		  and ($2::timestamptz is null or (r.created_at, r.id) `+cmp+` ($2::timestamptz, $3::uuid))
		order by r.created_at `+order+`, r.id `+order+`
		limit $4`,
		q.Status, q.CursorCreatedAt, q.CursorID, q.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.ModerationReport{}
	for rows.Next() {
		var rep models.ModerationReport
		if err := scanReport(rows, &rep); err != nil {
			return nil, err
		}
		out = append(out, rep)
	}
	return out, rows.Err()
}

// OpenReportCount is how many reports wait for the team.
func (r *ModerationRepository) OpenReportCount(ctx context.Context) (int, error) {
	var n int
	err := r.db.QueryRow(ctx, `select count(*) from moderation.reports where status = 'open'`).Scan(&n)
	return n, err
}

// GetReport loads one report.
func (r *ModerationRepository) GetReport(ctx context.Context, id uuid.UUID) (*models.ModerationReport, error) {
	rep := &models.ModerationReport{}
	err := scanReport(r.db.QueryRow(ctx, `
		select `+reportSelectCols+`
		from moderation.reports r
		where r.id = $1`, id), rep)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrReportNotFound
	}
	if err != nil {
		return nil, err
	}
	return rep, nil
}

// ReportCounts are the open reports on one piece of content and all
// reports ever made against its author.
func (r *ModerationRepository) ReportCounts(ctx context.Context, targetType string, targetID uuid.UUID, userType, userID *string) (onTarget, againstUser int, err error) {
	err = r.db.QueryRow(ctx, `
		select
		    (select count(*) from moderation.reports
		     where target_type = $1 and target_id = $2 and status = 'open'),
		    (select count(*) from moderation.reports
		     where $3::text is not null and reported_user_type = $3 and reported_user_id = $4)`,
		targetType, targetID, userType, userID).Scan(&onTarget, &againstUser)
	return onTarget, againstUser, err
}

// ResolveInput is the team's decision on a report.
type ResolveInput struct {
	ReportID  uuid.UUID
	AdminID   uuid.UUID
	Status    string // actioned | dismissed
	Removed   bool
	Suspended bool
	Note      *string
}

// ResolveReports closes the report and every other open report on the same
// content with the same decision, since they are about the same thing.
func (r *ModerationRepository) ResolveReports(ctx context.Context, in ResolveInput) (int, error) {
	tag, err := r.db.Exec(ctx, `
		update moderation.reports
		set status = $3, removed_content = $4, suspended_user = $5,
		    resolution_note = $6, resolved_by = $2, resolved_at = now()
		where id = $1
		   or (status = 'open'
		       and (target_type, target_id) = (select target_type, target_id from moderation.reports where id = $1))`,
		in.ReportID, in.AdminID, in.Status, in.Removed, in.Suspended, in.Note)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() == 0 {
		return 0, ErrReportNotFound
	}
	return int(tag.RowsAffected()), nil
}

// RemoveContent takes content down for everyone. It reports whether
// anything changed; removing something already gone is not an error.
func (r *ModerationRepository) RemoveContent(ctx context.Context, targetType string, id uuid.UUID) (bool, error) {
	switch targetType {
	case "reel_comment":
		tx, err := r.db.Begin(ctx)
		if err != nil {
			return false, err
		}
		defer tx.Rollback(ctx)
		var reelID uuid.UUID
		err = tx.QueryRow(ctx, `
			update social.reel_comments set status = 'hidden', updated_at = now()
			where id = $1 and status = 'visible'
			returning reel_id`, id).Scan(&reelID)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if _, err := tx.Exec(ctx, `
			update seller.reels
			set comment_count = greatest(comment_count - 1, 0), updated_at = now()
			where id = $1`, reelID); err != nil {
			return false, err
		}
		return true, tx.Commit(ctx)
	case "review":
		return r.execChanged(ctx, `
			update marketplace.product_reviews set status = 'hidden', updated_at = now()
			where id = $1 and status <> 'hidden'`, id)
	case "reel":
		return r.execChanged(ctx, `
			update seller.reels set status = 'removed', updated_at = now()
			where id = $1 and status <> 'removed'`, id)
	case "product":
		return r.execChanged(ctx, `
			update seller.products set status = 'removed', updated_at = now()
			where id = $1 and status <> 'removed'`, id)
	case "message":
		return r.execChanged(ctx, `
			update messaging.messages set deleted_at = now()
			where id = $1 and deleted_at is null`, id)
	default:
		// A shop is taken down by suspending its seller.
		return false, ErrNothingToRemove
	}
}

func (r *ModerationRepository) execChanged(ctx context.Context, sql string, args ...any) (bool, error) {
	tag, err := r.db.Exec(ctx, sql, args...)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// SuspendAccount ejects a customer or seller. A customer's existing sign-ins
// stop working at once; a suspended seller is refused on every seller route
// and their shops, products and reels leave the public site.
func (r *ModerationRepository) SuspendAccount(ctx context.Context, userType, userID string) (bool, error) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return false, ErrNoAccountToSuspend
	}
	switch userType {
	case "customer":
		return r.execChanged(ctx, `
			update customer.customers
			set status = 'suspended', sessions_valid_after = now(), updated_at = now()
			where id = $1 and status = 'active'`, id)
	case "seller":
		return r.execChanged(ctx, `
			update seller.sellers set status = 'suspended', updated_at = now()
			where id = $1 and status = 'active'`, id)
	default:
		return false, ErrNoAccountToSuspend
	}
}

// SetCustomerStatus suspends a customer or lets them back in. A deleted
// account is left alone.
func (r *ModerationRepository) SetCustomerStatus(ctx context.Context, customerID uuid.UUID, status string) error {
	tag, err := r.db.Exec(ctx, `
		update customer.customers
		set status = $2,
		    sessions_valid_after = case when $2 = 'suspended' then now() else sessions_valid_after end,
		    updated_at = now()
		where id = $1 and status in ('active', 'suspended')`, customerID, status)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCustomerNotFound
	}
	return nil
}

// AdminRecipient is an active admin who is told about new reports.
type AdminRecipient struct {
	Email string
	Name  string
}

// AdminRecipients lists the active admins.
func (r *ModerationRepository) AdminRecipients(ctx context.Context) ([]AdminRecipient, error) {
	rows, err := r.db.Query(ctx, `
		select email::text, coalesce(display_name, '')
		from admin.admin_users
		where status = 'active'
		order by created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminRecipient{}
	for rows.Next() {
		var a AdminRecipient
		if err := rows.Scan(&a.Email, &a.Name); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ── Blocks ──────────────────────────────────────────────────────────────

// CreateBlock records that blocker no longer wants to see or hear from the
// blocked person. Blocking again keeps the first block.
func (r *ModerationRepository) CreateBlock(ctx context.Context, blockerType string, blockerID uuid.UUID, blockedType, blockedID, label string) (uuid.UUID, bool, error) {
	var id uuid.UUID
	var created bool
	err := r.db.QueryRow(ctx, `
		insert into moderation.blocks (blocker_type, blocker_id, blocked_type, blocked_id, blocked_label)
		values ($1, $2, $3, $4, nullif($5, ''))
		on conflict (blocker_type, blocker_id, blocked_type, blocked_id)
		do update set blocked_label = coalesce(moderation.blocks.blocked_label, excluded.blocked_label)
		returning id, (xmax = 0)`,
		blockerType, blockerID, blockedType, blockedID, label).Scan(&id, &created)
	return id, created, err
}

// ListBlocks returns everyone the person has blocked, newest first.
func (r *ModerationRepository) ListBlocks(ctx context.Context, blockerType string, blockerID uuid.UUID) ([]models.ModerationBlock, error) {
	rows, err := r.db.Query(ctx, `
		select b.id, b.blocked_type,
		       coalesce(
		           case when b.blocked_type = 'seller'
		                then coalesce(nullif(btrim(se.trading_name), ''), se.legal_name) end,
		           nullif(btrim(b.blocked_label), ''),
		           'Anonymous'),
		       case when b.blocked_type = 'seller' then se.id end,
		       case when b.blocked_type = 'seller'
		            then array(select s.id from seller.shops s where s.seller_id = se.id order by s.created_at)
		            else '{}'::uuid[] end,
		       b.created_at
		from moderation.blocks b
		left join seller.sellers se on b.blocked_type = 'seller' and se.id::text = b.blocked_id
		where b.blocker_type = $1 and b.blocker_id = $2
		order by b.created_at desc, b.id desc`, blockerType, blockerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.ModerationBlock{}
	for rows.Next() {
		var b models.ModerationBlock
		if err := rows.Scan(&b.ID, &b.BlockedType, &b.DisplayName, &b.SellerID, &b.ShopIDs, &b.CreatedAt); err != nil {
			return nil, err
		}
		if b.ShopIDs == nil {
			b.ShopIDs = []uuid.UUID{}
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// DeleteBlock unblocks. Only the person who blocked can.
func (r *ModerationRepository) DeleteBlock(ctx context.Context, blockerType string, blockerID, blockID uuid.UUID) error {
	tag, err := r.db.Exec(ctx, `
		delete from moderation.blocks
		where id = $1 and blocker_type = $2 and blocker_id = $3`, blockID, blockerType, blockerID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrBlockNotFound
	}
	return nil
}

// BlockedSellerIDs are the sellers a customer has blocked.
func (r *ModerationRepository) BlockedSellerIDs(ctx context.Context, customerID uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := r.db.Query(ctx, `
		select blocked_id from moderation.blocks
		where blocker_type = 'customer' and blocker_id = $1 and blocked_type = 'seller'`, customerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]bool{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if id, err := uuid.Parse(raw); err == nil {
			out[id] = true
		}
	}
	return out, rows.Err()
}

// BlockedEitherWay reports whether either person has blocked the other.
func (r *ModerationRepository) BlockedEitherWay(ctx context.Context, aType string, aID uuid.UUID, bType string, bID uuid.UUID) (bool, error) {
	var blocked bool
	err := r.db.QueryRow(ctx, `
		select exists(
		    select 1 from moderation.blocks
		    where (blocker_type = $1 and blocker_id = $2 and blocked_type = $3 and blocked_id = $6)
		       or (blocker_type = $3 and blocker_id = $4 and blocked_type = $1 and blocked_id = $5))`,
		aType, aID, bType, bID, aID.String(), bID.String()).Scan(&blocked)
	return blocked, err
}

// ConversationBlocked reports whether the sender and any other customer or
// seller in the conversation have blocked each other. Support staff are
// never blocked.
func (r *ModerationRepository) ConversationBlocked(ctx context.Context, conversationID, senderID uuid.UUID, senderRole string) (bool, error) {
	var blocked bool
	err := r.db.QueryRow(ctx, `
		select exists(
		    select 1
		    from messaging.conversation_participants op
		    join moderation.blocks b
		      on (b.blocker_type = $3 and b.blocker_id = $2
		          and b.blocked_type = op.role and b.blocked_id = op.user_id::text)
		      or (b.blocker_type = op.role and b.blocker_id = op.user_id
		          and b.blocked_type = $3 and b.blocked_id = $4)
		    where op.conversation_id = $1
		      and op.user_id <> $2
		      and op.role in ('customer', 'seller'))`,
		conversationID, senderID, senderRole, senderID.String()).Scan(&blocked)
	return blocked, err
}
