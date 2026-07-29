// Package notice owns the notice board and the notification outbox.
//
// They live together because publishing is the join between them: a notice is
// content, a notification is a delivery attempt, and the fan-out from one to the
// other is the only interesting logic in either. Splitting them would put that
// fan-out in a third place that imports both.
//
// Absence alerts, and later fee reminders and exam schedules, write into the
// same outbox. One retry policy, one dedupe rule, one table to look at when a
// school says the message never arrived.
package notice

import (
	"time"

	"github.com/google/uuid"
)

type Notice struct {
	ID            uuid.UUID  `json:"id"`
	BranchID      uuid.UUID  `json:"branch_id"`
	Title         string     `json:"title"`
	Body          string     `json:"body"`
	Category      string     `json:"category"`
	AttachmentKey *string    `json:"attachment_key"`
	Status        string     `json:"status"`
	PublishAt     *time.Time `json:"publish_at"`
	PublishedAt   *time.Time `json:"published_at"`
	ExpiresOn     *string    `json:"expires_on"`
	IsPinned      bool       `json:"is_pinned"`
	Channels      []string   `json:"channels"`
	Targets       []Target   `json:"targets,omitempty"`
	// Populated on the reader's own list: whether this user has opened it.
	IsRead bool `json:"is_read"`
	// Populated for authors: how many recipients have opened it. Not omitempty —
	// a genuine zero and "this view does not compute it" both render as absent,
	// and a UI cannot tell "nobody has read it" from "we did not ask".
	ReadCount int       `json:"read_count"`
	CreatedAt time.Time `json:"created_at"`
}

type Target struct {
	TargetType string     `json:"target_type"` // all | role | class | section | student | staff
	TargetID   *uuid.UUID `json:"target_id"`
	RoleKey    *string    `json:"role_key"`
	// Resolved for display: 'Class VIII-A', 'All teachers'.
	Label string `json:"label,omitempty"`
}

type CreateRequest struct {
	Title         string     `json:"title"    binding:"required,min=3,max=200"`
	Body          string     `json:"body"     binding:"required,min=1,max=20000"`
	Category      string     `json:"category" binding:"omitempty,oneof=general holiday exam event fee urgent"`
	AttachmentKey string     `json:"attachment_key"`
	ExpiresOn     string     `json:"expires_on"`
	IsPinned      bool       `json:"is_pinned"`
	Channels      []string   `json:"channels" binding:"omitempty,dive,oneof=in_app push sms whatsapp email"`
	Targets       []Target   `json:"targets"  binding:"required,min=1,dive"`
	BranchID      *uuid.UUID `json:"branch_id"`
}

type UpdateRequest struct {
	Title     *string  `json:"title"`
	Body      *string  `json:"body"`
	Category  *string  `json:"category" binding:"omitempty,oneof=general holiday exam event fee urgent"`
	ExpiresOn *string  `json:"expires_on"`
	IsPinned  *bool    `json:"is_pinned"`
	Channels  []string `json:"channels" binding:"omitempty,dive,oneof=in_app push sms whatsapp email"`
	Targets   []Target `json:"targets"`
}

type PublishRequest struct {
	// Empty publishes now. Set to schedule; the dispatcher picks it up.
	PublishAt string `json:"publish_at"`
}

type PublishResult struct {
	NoticeID   uuid.UUID `json:"notice_id"`
	Status     string    `json:"status"`
	Recipients int       `json:"recipients"`
	// Queued is false for a scheduled notice: nothing has been sent yet.
	Queued bool `json:"queued"`
}

// ─── the outbox / inbox ──────────────────────────────────────────────────────

type Notification struct {
	ID        uuid.UUID  `json:"id"`
	Kind      string     `json:"kind"`
	Subject   *string    `json:"subject"`
	Body      string     `json:"body"`
	Channel   *string    `json:"channel"`
	Status    string     `json:"status"`
	CreatedAt time.Time  `json:"created_at"`
	ReadAt    *time.Time `json:"read_at"`
}

// Pending is one row the dispatcher has claimed. It carries everything a
// provider needs so the worker never re-queries per message.
type Pending struct {
	ID       uuid.UUID
	Kind     string
	Subject  string
	Body     string
	Phone    string
	Email    string
	Channels []string
	HasUser  bool
	Tokens   []string
}

// Recipient is one resolved target of a notice fan-out.
type Recipient struct {
	UserID    *uuid.UUID
	StudentID *uuid.UUID
	Phone     string
	Email     string
}

type DeviceRequest struct {
	Token    string `json:"token"    binding:"required,min=8,max=512"`
	Platform string `json:"platform" binding:"required,oneof=android ios web"`
}
