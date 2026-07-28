package tenant

import (
	"time"

	"github.com/google/uuid"
)

type School struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	Slug         string    `json:"slug"`
	SchemaName   string    `json:"schema_name"`
	Tier         string    `json:"tier"`
	Status       string    `json:"status"`
	ContactEmail *string   `json:"contact_email"`
	ContactPhone *string   `json:"contact_phone"`
	CreatedAt    time.Time `json:"created_at"`
}

type Branch struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Code      string    `json:"code"`
	Address   *string   `json:"address"`
	City      *string   `json:"city"`
	State     *string   `json:"state"`
	Pincode   *string   `json:"pincode"`
	Phone     *string   `json:"phone"`
	Email     *string   `json:"email"`
	IsPrimary bool      `json:"is_primary"`
	IsActive  bool      `json:"is_active"`
	CreatedAt time.Time `json:"created_at"`
}

type Role struct {
	ID          uuid.UUID `json:"id"`
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	Description *string   `json:"description"`
	IsSystem    bool      `json:"is_system"`
}

// ─── DTOs ─────────────────────────────────────────────────────────────────────

// ProvisionRequest onboards a whole school in one call: schema, migrations,
// seeded roles, primary branch and the first admin login.
type ProvisionRequest struct {
	Name         string `json:"name"          binding:"required,min=3,max=200"`
	Slug         string `json:"slug"          binding:"required,min=3,max=50,alphanum|contains=-"`
	ContactEmail string `json:"contact_email" binding:"omitempty,email"`
	ContactPhone string `json:"contact_phone" binding:"omitempty,min=10,max=15"`

	BranchName string `json:"branch_name" binding:"required,min=2,max=200"`
	BranchCode string `json:"branch_code" binding:"required,min=2,max=20"`

	AdminName     string `json:"admin_name"     binding:"required,min=2,max=200"`
	AdminEmail    string `json:"admin_email"    binding:"required,email"`
	AdminPhone    string `json:"admin_phone"    binding:"omitempty,min=10,max=15"`
	AdminPassword string `json:"admin_password" binding:"required,min=10"`
}

type ProvisionResponse struct {
	School  School  `json:"school"`
	Branch  Branch  `json:"branch"`
	AdminID string  `json:"admin_user_id"`
	Applied int     `json:"migrations_applied"`
	Warning *string `json:"warning,omitempty"`
}

type CreateBranchRequest struct {
	Name    string `json:"name" binding:"required,min=2,max=200"`
	Code    string `json:"code" binding:"required,min=2,max=20"`
	Address string `json:"address"`
	City    string `json:"city"`
	State   string `json:"state"`
	Pincode string `json:"pincode"`
	Phone   string `json:"phone"`
	Email   string `json:"email" binding:"omitempty,email"`
}
