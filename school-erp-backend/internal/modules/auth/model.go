package auth

import (
	"time"

	"github.com/google/uuid"
)

type User struct {
	ID                 uuid.UUID  `json:"id"`
	TenantID           *uuid.UUID `json:"tenant_id"`
	BranchID           *uuid.UUID `json:"branch_id"`
	RoleID             *uuid.UUID `json:"role_id"`
	RoleKey            string     `json:"role_key"`
	Email              *string    `json:"email"`
	Phone              *string    `json:"phone"`
	FullName           string     `json:"full_name"`
	Status             string     `json:"status"`
	MustChangePassword bool       `json:"must_change_password"`
	LastLoginAt        *time.Time `json:"last_login_at"`

	PasswordHash   string     `json:"-"`
	FailedAttempts int        `json:"-"`
	LockedUntil    *time.Time `json:"-"`
}

type RefreshToken struct {
	ID         uuid.UUID
	UserID     uuid.UUID
	FamilyID   uuid.UUID
	ExpiresAt  time.Time
	RevokedAt  *time.Time
	ReplacedBy *uuid.UUID
}

// ─── DTOs ─────────────────────────────────────────────────────────────────────

type LoginRequest struct {
	// Identifier is an email or a phone number — Indian school staff overwhelmingly
	// log in with a phone, parents almost always do.
	Identifier string `json:"identifier" binding:"required"`
	Password   string `json:"password"   binding:"required,min=8"`
	// SchoolCode is tenants.slug, and it is deliberately optional.
	//
	// Identifiers are unique per school, not globally, so one phone number can
	// now belong to a parent at two schools. That is the whole point of the
	// change — but demanding a school code from every user to serve the rare
	// case would be a worse product for the common one, and it would break every
	// existing login.
	//
	// So the code is only required when the identifier is genuinely ambiguous:
	// one match logs straight in, several return school_code_required together
	// with the list of schools to choose from. A parent with one child answers
	// nothing extra; a parent with two children answers once.
	SchoolCode string `json:"school_code"`
}

// PlatformCode is the reserved school code for platform admins, who have no
// tenant and therefore no slug. It cannot collide with a real school: slugs are
// validated against ^[a-z0-9]... so none of them can begin with '@'.
const PlatformCode = "@platform"

// SchoolChoice is one option in a school_code_required response. It carries the
// code to resend and the name to show; nothing about the account itself, since
// this is returned to a caller who has proved a password but not yet a school.
type SchoolChoice struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type TokenPair struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
	TokenType    string    `json:"token_type"`
}

type LoginResponse struct {
	TokenPair
	User User `json:"user"`
}

type RefreshRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required"`
}

type ChangePasswordRequest struct {
	CurrentPassword string `json:"current_password" binding:"required"`
	NewPassword     string `json:"new_password"     binding:"required,min=8"`
}

type MeResponse struct {
	User        User              `json:"user"`
	Tenant      *TenantSummary    `json:"tenant,omitempty"`
	Permissions map[string]string `json:"permissions"`
}

type TenantSummary struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Slug string    `json:"slug"`
}
