package services

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"myapp/internal/models"
	"myapp/internal/repository"
)

var (
	ErrInvalidReport         = errors.New("invalid report")
	ErrReportTargetNotFound  = errors.New("content not found")
	ErrReportOwnContent      = errors.New("you cannot report or block yourself")
	ErrCannotBlock           = errors.New("this person cannot be blocked")
	ErrModerationNotFound    = errors.New("report not found")
	ErrModerationBlockAbsent = errors.New("block not found")
	ErrInvalidResolution     = errors.New("invalid decision")
)

// reportReasons are the reasons a person can pick. "blocked" is only ever
// set by a block.
var reportReasons = map[string]string{
	"spam":       "Spam or misleading",
	"harassment": "Harassment or bullying",
	"hate":       "Hate speech or symbols",
	"sexual":     "Nudity or sexual content",
	"violence":   "Violence or threats",
	"scam":       "Scam or fraud",
	"illegal":    "Illegal or prohibited goods",
	"other":      "Something else",
	"blocked":    "Blocked by a user",
}

var reportTargetLabels = map[string]string{
	"reel_comment": "a reel comment",
	"review":       "a review",
	"reel":         "a reel",
	"product":      "a product",
	"shop":         "a shop",
	"message":      "a chat message",
}

const (
	maxReportDetails  = 1000
	maxReportSnapshot = 4000
	defaultReportPage = 30
	maxReportPage     = 100
)

// ModerationActor is the signed-in customer or seller reporting or blocking.
type ModerationActor struct {
	Type string // customer | seller
	ID   uuid.UUID
}

// ModerationService handles reports and blocks, and the team's decisions.
type ModerationService struct {
	repo   *repository.ModerationRepository
	email  *EmailService
	webURL string
}

func NewModerationService(repo *repository.ModerationRepository, email *EmailService, webURL string) *ModerationService {
	return &ModerationService{repo: repo, email: email, webURL: strings.TrimRight(webURL, "/")}
}

// ReportInput is POST /reports.
type ReportInput struct {
	TargetType string  `json:"target_type"`
	TargetID   string  `json:"target_id"`
	Reason     string  `json:"reason"`
	Details    *string `json:"details"`
}

// BlockInput is POST /blocks: block whoever posted this content.
type BlockInput struct {
	TargetType string `json:"target_type"`
	TargetID   string `json:"target_id"`
	// Optional: why, passed on to the team with the block.
	Reason  *string `json:"reason"`
	Details *string `json:"details"`
}

// ReportReceipt is what the reporter gets back.
type ReportReceipt struct {
	ID        uuid.UUID `json:"id"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	Message   string    `json:"message"`
}

func truncateRunes(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	return string([]rune(text)[:max])
}

func optionalDetails(in *string) *string {
	if in == nil {
		return nil
	}
	text := strings.TrimSpace(*in)
	if text == "" {
		return nil
	}
	text = truncateRunes(text, maxReportDetails)
	return &text
}

// loadTarget finds the content and checks the actor may act on it. A chat
// message can only be reported by someone in that chat.
func (s *ModerationService) loadTarget(ctx context.Context, actor ModerationActor, targetType, targetID string) (*repository.ModerationTarget, error) {
	targetType = strings.ToLower(strings.TrimSpace(targetType))
	if _, ok := reportTargetLabels[targetType]; !ok {
		return nil, ErrInvalidReport
	}
	id, err := uuid.Parse(strings.TrimSpace(targetID))
	if err != nil {
		return nil, ErrInvalidReport
	}
	target, err := s.repo.Target(ctx, targetType, id)
	if err != nil {
		if errors.Is(err, repository.ErrModerationTargetNotFound) {
			return nil, ErrReportTargetNotFound
		}
		return nil, err
	}
	if targetType == "message" {
		ok, err := s.repo.IsParticipant(ctx, *target.ConversationID, actor.ID, actor.Type)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrReportTargetNotFound
		}
	}
	if target.OwnerType == actor.Type && target.OwnerID == actor.ID.String() {
		return nil, ErrReportOwnContent
	}
	return target, nil
}

func (s *ModerationService) newReport(actor ModerationActor, target *repository.ModerationTarget, reason, source string, details *string) *models.ModerationReport {
	rep := &models.ModerationReport{
		ReporterType: actor.Type,
		ReporterID:   actor.ID,
		TargetType:   target.Type,
		TargetID:     target.ID,
		Reason:       reason,
		Details:      details,
		Source:       source,
	}
	if target.OwnerType == "customer" || target.OwnerType == "seller" || target.OwnerType == "guest" {
		ownerType, ownerID := target.OwnerType, target.OwnerID
		rep.ReportedUserType, rep.ReportedUserID = &ownerType, &ownerID
	}
	if snapshot := strings.TrimSpace(target.Content); snapshot != "" {
		snapshot = truncateRunes(snapshot, maxReportSnapshot)
		rep.ContentSnapshot = &snapshot
	}
	return rep
}

// Report files a report and tells the team.
func (s *ModerationService) Report(ctx context.Context, actor ModerationActor, in ReportInput) (*ReportReceipt, error) {
	reason := strings.ToLower(strings.TrimSpace(in.Reason))
	if _, ok := reportReasons[reason]; !ok || reason == "blocked" {
		return nil, ErrInvalidReport
	}
	target, err := s.loadTarget(ctx, actor, in.TargetType, in.TargetID)
	if err != nil {
		return nil, err
	}
	rep := s.newReport(actor, target, reason, "report", optionalDetails(in.Details))
	created, err := s.repo.CreateReport(ctx, rep)
	if err != nil {
		return nil, err
	}
	if created {
		s.alertAdmins(ctx, rep, target)
	}
	return &ReportReceipt{
		ID: rep.ID, Status: rep.Status, CreatedAt: rep.CreatedAt,
		Message: "Thanks for telling us. Our team reviews every report within 24 hours.",
	}, nil
}

// Block blocks whoever posted the content: their posts disappear for the
// blocker at once, neither can message the other, and the team is told.
func (s *ModerationService) Block(ctx context.Context, actor ModerationActor, in BlockInput) (*models.ModerationBlock, error) {
	target, err := s.loadTarget(ctx, actor, in.TargetType, in.TargetID)
	if err != nil {
		return nil, err
	}
	switch target.OwnerType {
	case "customer", "seller", "guest":
	default:
		// Support staff, or content with no author left.
		return nil, ErrCannotBlock
	}
	blockID, _, err := s.repo.CreateBlock(ctx, actor.Type, actor.ID, target.OwnerType, target.OwnerID, target.OwnerLabel)
	if err != nil {
		return nil, err
	}

	reason := "blocked"
	if in.Reason != nil {
		if r := strings.ToLower(strings.TrimSpace(*in.Reason)); r != "" {
			if _, ok := reportReasons[r]; ok {
				reason = r
			}
		}
	}
	rep := s.newReport(actor, target, reason, "block", optionalDetails(in.Details))
	if created, err := s.repo.CreateReport(ctx, rep); err != nil {
		// The block stands even if the team's copy could not be filed.
		log.Printf("moderation: block %s saved but its report failed: %v", blockID, err)
	} else if created {
		s.alertAdmins(ctx, rep, target)
	}

	blocks, err := s.repo.ListBlocks(ctx, actor.Type, actor.ID)
	if err != nil {
		return nil, err
	}
	for i := range blocks {
		if blocks[i].ID == blockID {
			return &blocks[i], nil
		}
	}
	return nil, ErrModerationBlockAbsent
}

// ListBlocks returns everyone the actor has blocked.
func (s *ModerationService) ListBlocks(ctx context.Context, actor ModerationActor) ([]models.ModerationBlock, error) {
	return s.repo.ListBlocks(ctx, actor.Type, actor.ID)
}

// Unblock removes one of the actor's blocks.
func (s *ModerationService) Unblock(ctx context.Context, actor ModerationActor, blockID string) error {
	id, err := uuid.Parse(strings.TrimSpace(blockID))
	if err != nil {
		return ErrModerationBlockAbsent
	}
	if err := s.repo.DeleteBlock(ctx, actor.Type, actor.ID, id); err != nil {
		if errors.Is(err, repository.ErrBlockNotFound) {
			return ErrModerationBlockAbsent
		}
		return err
	}
	return nil
}

// alertAdmins emails every active admin. A failure is logged: the report is
// saved either way and shows in the admin queue.
func (s *ModerationService) alertAdmins(ctx context.Context, rep *models.ModerationReport, target *repository.ModerationTarget) {
	if s.email == nil {
		return
	}
	admins, err := s.repo.AdminRecipients(ctx)
	if err != nil {
		log.Printf("moderation: report %s: could not list admins: %v", rep.ID, err)
		return
	}
	alert := ModerationAlert{
		ReportID:    rep.ID.String(),
		TargetLabel: reportTargetLabels[rep.TargetType],
		Reason:      reportReasons[rep.Reason],
		FromBlock:   rep.Source == "block",
		Author:      target.OwnerLabel,
		ReviewURL:   s.webURL + "/admin/reports/" + rep.ID.String(),
	}
	// A private chat message is not copied into email.
	if rep.TargetType != "message" {
		alert.Snippet = target.Content
	}
	for _, a := range admins {
		if err := s.email.SendModerationAlert(ctx, a.Email, a.Name, alert); err != nil {
			log.Printf("moderation: report %s: alert to admin failed: %v", rep.ID, err)
		}
	}
}

// ── Admin ───────────────────────────────────────────────────────────────

type reportCursor struct {
	CreatedAt time.Time `json:"c"`
	ID        uuid.UUID `json:"i"`
}

// ListReports returns a page of the queue. Status is open (the default),
// actioned, dismissed or all.
func (s *ModerationService) ListReports(ctx context.Context, status, cursor string, limit int) (*models.ModerationReportList, error) {
	status = strings.ToLower(strings.TrimSpace(status))
	switch status {
	case "":
		status = "open"
	case "all":
		status = ""
	case "open", "actioned", "dismissed":
	default:
		return nil, ErrInvalidReport
	}
	if limit <= 0 {
		limit = defaultReportPage
	}
	if limit > maxReportPage {
		limit = maxReportPage
	}
	q := repository.ReportListQuery{Status: status, Limit: limit + 1}
	if cursor = strings.TrimSpace(cursor); cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return nil, ErrInvalidCursor
		}
		var c reportCursor
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, ErrInvalidCursor
		}
		q.CursorCreatedAt, q.CursorID = &c.CreatedAt, &c.ID
	}
	items, err := s.repo.ListReports(ctx, q)
	if err != nil {
		return nil, err
	}
	out := &models.ModerationReportList{Items: items}
	if len(items) > limit {
		out.Items = items[:limit]
		last := out.Items[limit-1]
		raw, _ := json.Marshal(reportCursor{CreatedAt: last.CreatedAt, ID: last.ID})
		next := base64.RawURLEncoding.EncodeToString(raw)
		out.NextCursor = &next
	}
	if out.OpenCount, err = s.repo.OpenReportCount(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// GetReport returns one report with the content as it is now.
func (s *ModerationService) GetReport(ctx context.Context, reportID string) (*models.ModerationReportDetails, error) {
	id, err := uuid.Parse(strings.TrimSpace(reportID))
	if err != nil {
		return nil, ErrModerationNotFound
	}
	rep, err := s.repo.GetReport(ctx, id)
	if err != nil {
		if errors.Is(err, repository.ErrReportNotFound) {
			return nil, ErrModerationNotFound
		}
		return nil, err
	}
	d := &models.ModerationReportDetails{ModerationReport: *rep}
	target, err := s.repo.Target(ctx, rep.TargetType, rep.TargetID)
	switch {
	case errors.Is(err, repository.ErrModerationTargetNotFound):
		gone := "deleted"
		d.ContentStatus = &gone
	case err != nil:
		return nil, err
	default:
		status, content := target.Status, target.Content
		d.ContentStatus, d.ContentNow = &status, &content
		d.ProductID, d.ShopID, d.ReelID, d.ConversationID = target.ProductID, target.ShopID, target.ReelID, target.ConversationID
		d.CanRemove = rep.TargetType != "shop" && contentIsLive(rep.TargetType, status)
	}
	if rep.ReportedUserType != nil && (*rep.ReportedUserType == "customer" || *rep.ReportedUserType == "seller") {
		d.CanSuspend = rep.ReportedUserStatus != nil && *rep.ReportedUserStatus == "active"
	}
	d.OpenReportsOnTarget, d.ReportsAgainstUser, err = s.repo.ReportCounts(ctx, rep.TargetType, rep.TargetID, rep.ReportedUserType, rep.ReportedUserID)
	if err != nil {
		return nil, err
	}
	return d, nil
}

// contentIsLive reports whether the content can still be seen, so removing
// it would change something.
func contentIsLive(targetType, status string) bool {
	switch targetType {
	case "reel_comment", "message":
		return status == "visible"
	case "review":
		return status != "hidden"
	case "reel", "product":
		return status != "removed"
	}
	return false
}

// ResolveReportInput is the team's decision.
type ResolveReportInput struct {
	// Action is "remove" to take the content down, or "keep" to leave it.
	Action      string  `json:"action"`
	SuspendUser bool    `json:"suspend_user"`
	Note        *string `json:"note"`
}

// ResolveReport carries out the decision and closes this report and every
// other open report on the same content.
func (s *ModerationService) ResolveReport(ctx context.Context, adminID, reportID string, in ResolveReportInput) (*models.ModerationReportDetails, error) {
	admin, err := uuid.Parse(adminID)
	if err != nil {
		return nil, ErrUnauthorized
	}
	details, err := s.GetReport(ctx, reportID)
	if err != nil {
		return nil, err
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action != "remove" && action != "keep" {
		return nil, ErrInvalidResolution
	}

	removed := false
	if action == "remove" {
		if details.TargetType == "shop" {
			// A shop comes down with its seller's suspension.
			if !in.SuspendUser {
				return nil, ErrInvalidResolution
			}
		} else if _, err := s.repo.RemoveContent(ctx, details.TargetType, details.TargetID); err != nil {
			if !errors.Is(err, repository.ErrNothingToRemove) {
				return nil, err
			}
		} else {
			removed = true
		}
	}

	suspended := false
	if in.SuspendUser {
		if details.ReportedUserType == nil || details.ReportedUserID == nil {
			return nil, ErrInvalidResolution
		}
		if _, err := s.repo.SuspendAccount(ctx, *details.ReportedUserType, *details.ReportedUserID); err != nil {
			if errors.Is(err, repository.ErrNoAccountToSuspend) {
				return nil, ErrInvalidResolution
			}
			return nil, err
		}
		suspended = true
	}

	status := "dismissed"
	if removed || suspended {
		status = "actioned"
	}
	if _, err := s.repo.ResolveReports(ctx, repository.ResolveInput{
		ReportID: details.ID, AdminID: admin, Status: status,
		Removed: removed, Suspended: suspended, Note: optionalDetails(in.Note),
	}); err != nil {
		if errors.Is(err, repository.ErrReportNotFound) {
			return nil, ErrModerationNotFound
		}
		return nil, err
	}
	return s.GetReport(ctx, reportID)
}

// SetCustomerStatus suspends a customer or lets them back in.
func (s *ModerationService) SetCustomerStatus(ctx context.Context, customerID, status string) error {
	id, err := uuid.Parse(strings.TrimSpace(customerID))
	if err != nil {
		return ErrCustomerNotFound
	}
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "active" && status != "suspended" {
		return ErrInvalidResolution
	}
	if err := s.repo.SetCustomerStatus(ctx, id, status); err != nil {
		if errors.Is(err, repository.ErrCustomerNotFound) {
			return ErrCustomerNotFound
		}
		return err
	}
	return nil
}

// ChatBlocked reports whether the sender and anyone else in the
// conversation have blocked each other.
func (s *ModerationService) ChatBlocked(ctx context.Context, conversationID, senderID uuid.UUID, senderRole string) (bool, error) {
	return s.repo.ConversationBlocked(ctx, conversationID, senderID, senderRole)
}

// PairBlocked reports whether either of two people blocked the other.
func (s *ModerationService) PairBlocked(ctx context.Context, aType string, aID uuid.UUID, bType string, bID uuid.UUID) (bool, error) {
	return s.repo.BlockedEitherWay(ctx, aType, aID, bType, bID)
}

// BlockedSellers are the sellers a customer has blocked.
func (s *ModerationService) BlockedSellers(ctx context.Context, customerID string) (map[uuid.UUID]bool, error) {
	id, err := uuid.Parse(customerID)
	if err != nil {
		return map[uuid.UUID]bool{}, nil
	}
	return s.repo.BlockedSellerIDs(ctx, id)
}
