// Package staff owns employee records: teachers, accountants, librarians and
// everyone else the school employs.
//
// A staff record is deliberately independent of a login. Schools import their
// whole roster on day one and provision logins later (or never, for support
// staff), so staff.user_id stays nullable.
package staff

import (
	"time"

	"github.com/google/uuid"
)

type Staff struct {
	ID            uuid.UUID  `json:"id"`
	BranchID      uuid.UUID  `json:"branch_id"`
	UserID        *uuid.UUID `json:"user_id"`
	EmployeeCode  string     `json:"employee_code"`
	FirstName     string     `json:"first_name"`
	LastName      *string    `json:"last_name"`
	Gender        *string    `json:"gender"`
	DateOfBirth   *string    `json:"date_of_birth"`
	DateOfJoining *string    `json:"date_of_joining"`
	Department    *string    `json:"department"`
	Designation   *string    `json:"designation"`
	Qualification *string    `json:"qualification"`
	Phone         *string    `json:"phone"`
	Email         *string    `json:"email"`
	BloodGroup    *string    `json:"blood_group"`
	Address       *string    `json:"address"`
	City          *string    `json:"city"`
	PhotoKey      *string    `json:"photo_key"`
	Status        string     `json:"status"`
	CreatedAt     time.Time  `json:"created_at"`
}

type ListQuery struct {
	Search  string
	Status  string
	Page    int
	PerPage int
}

type CreateRequest struct {
	EmployeeCode  string     `json:"employee_code" binding:"required,min=1,max=30"`
	FirstName     string     `json:"first_name"    binding:"required,min=1,max=100"`
	LastName      string     `json:"last_name"     binding:"omitempty,max=100"`
	Gender        string     `json:"gender"        binding:"omitempty,oneof=male female other"`
	DateOfBirth   string     `json:"date_of_birth"`
	DateOfJoining string     `json:"date_of_joining"`
	DepartmentID  *uuid.UUID `json:"department_id"`
	DesignationID *uuid.UUID `json:"designation_id"`
	Qualification string     `json:"qualification"`
	Phone         string     `json:"phone" binding:"omitempty,min=10,max=15"`
	Email         string     `json:"email" binding:"omitempty,email"`
	BloodGroup    string     `json:"blood_group"`
	Address       string     `json:"address"`
	City          string     `json:"city"`
	State         string     `json:"state"`
	Pincode       string     `json:"pincode"`
	BranchID      *uuid.UUID `json:"branch_id"`
}

type UpdateRequest struct {
	FirstName     *string    `json:"first_name"`
	LastName      *string    `json:"last_name"`
	Gender        *string    `json:"gender" binding:"omitempty,oneof=male female other"`
	DateOfBirth   *string    `json:"date_of_birth"`
	DateOfJoining *string    `json:"date_of_joining"`
	DepartmentID  *uuid.UUID `json:"department_id"`
	DesignationID *uuid.UUID `json:"designation_id"`
	Qualification *string    `json:"qualification"`
	Phone         *string    `json:"phone"`
	Email         *string    `json:"email" binding:"omitempty,email"`
	BloodGroup    *string    `json:"blood_group"`
	Address       *string    `json:"address"`
	City          *string    `json:"city"`
	Status        *string    `json:"status" binding:"omitempty,oneof=active on_leave suspended left"`
}

type Lookup struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}
