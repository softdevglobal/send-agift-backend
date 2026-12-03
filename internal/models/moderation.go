package models

import (
	"time"

	"github.com/google/uuid"
)

// ModerationReport maps to moderation.reports: one person flagging one piece
// of content, or a block, which files a report so the team sees it too.
type ModerationReport struct {
	ID               uuid.UUID  `json:"id"`
	ReporterType     string     `json:"reporter_type"` // customer | seller
	ReporterID       uuid.UUID  `json:"reporter_id"`
	TargetType       string     `json:"target_type"` // reel_comment | review | reel | product | shop | message
	TargetID         uuid.UUID  `json:"target_id"`
	ReportedUserType *string    `json:"reported_user_type,omitempty"` // customer | seller | guest
	ReportedUserID   *string    `json:"reported_user_id,omitempty"`
	Reason           string     `json:"reason"`
	Details          *string    `json:"details,omitempty"`
	ContentSnapshot  *string    `json:"content_snapshot,omitempty"`
	Source           string     `json:"source"` // report | block
	Status           string     `json:"status"` // open | actioned | dismissed
	RemovedContent   bool       `json:"removed_content"`
	SuspendedUser    bool       `json:"suspended_user"`
	ResolutionNote   *string    `json:"resolution_note,omitempty"`
	ResolvedBy       *uuid.UUID `json:"resolved_by,omitempty"`
	ResolvedAt       *time.Time `json:"resolved_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`

	// Filled for the admin screens.
	ReporterName       *string `json:"reporter_name,omitempty"`
	ReportedUserName   *string `json:"reported_user_name,omitempty"`
	ReportedUserStatus *string `json:"reported_user_status,omitempty"`
}

// ModerationReportDetails is one report as the admin screen shows it: the
// report, what the content looks like now, and how often its author has
// been reported.
type ModerationReportDetails struct {
	ModerationReport
	// Live state of the content: visible, published, hidden, removed, deleted…
	ContentStatus *string `json:"content_status,omitempty"`
	// The content as it reads now, which may differ from the snapshot.
	ContentNow *string `json:"content_now,omitempty"`
	// Where the content lives, so the admin can open it.
	ProductID      *uuid.UUID `json:"product_id,omitempty"`
	ShopID         *uuid.UUID `json:"shop_id,omitempty"`
	ReelID         *uuid.UUID `json:"reel_id,omitempty"`
	ConversationID *uuid.UUID `json:"conversation_id,omitempty"`
	// Open reports on this same content, this one included.
	OpenReportsOnTarget int `json:"open_reports_on_target"`
	// All reports ever made against this author.
	ReportsAgainstUser int `json:"reports_against_user"`
	// Whether "remove" and "suspend" mean anything for this report.
	CanRemove  bool `json:"can_remove"`
	CanSuspend bool `json:"can_suspend"`
}

// ModerationReportList is a page of reports with the open count for badges.
type ModerationReportList struct {
	Items      []ModerationReport `json:"items"`
	NextCursor *string            `json:"next_cursor,omitempty"`
	OpenCount  int                `json:"open_count"`
}

// ModerationBlock is one person the signed-in user has blocked. A blocked
// customer's id is never sent back: blocking an anonymous commenter must not
// reveal who they are.
type ModerationBlock struct {
	ID          uuid.UUID   `json:"id"`
	BlockedType string      `json:"blocked_type"` // customer | seller | guest
	DisplayName string      `json:"display_name"`
	SellerID    *uuid.UUID  `json:"seller_id,omitempty"`
	ShopIDs     []uuid.UUID `json:"shop_ids"`
	CreatedAt   time.Time   `json:"created_at"`
}
