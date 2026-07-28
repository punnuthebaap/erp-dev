// Package student owns the student record, the per-session enrolment that places
// them in a class and section, and their guardians.
//
// The key modelling point: a student's class/section is NOT on the student row.
// It lives in student_enrollments, one row per academic session, so promotion,
// repetition and mid-year transfer are all expressible and last year's placement
// stays answerable forever.
package student

import (
	"time"

	"github.com/google/uuid"
)

type Student struct {
	ID            uuid.UUID  `json:"id"`
	BranchID      uuid.UUID  `json:"branch_id"`
	UserID        *uuid.UUID `json:"user_id"`
	AdmissionNo   string     `json:"admission_no"`
	AdmissionDate *string    `json:"admission_date"`
	FirstName     string     `json:"first_name"`
	LastName      *string    `json:"last_name"`
	Gender        *string    `json:"gender"`
	DateOfBirth   *string    `json:"date_of_birth"`
	BloodGroup    *string    `json:"blood_group"`
	Category      *string    `json:"category"`
	House         *string    `json:"house"`
	Religion      *string    `json:"religion"`
	ApaarID       *string    `json:"apaar_id"`
	Phone         *string    `json:"phone"`
	Email         *string    `json:"email"`
	Address       *string    `json:"address"`
	City          *string    `json:"city"`
	PhotoKey      *string    `json:"photo_key"`
	Status        string     `json:"status"`
	CreatedAt     time.Time  `json:"created_at"`

	// Current-session placement, flattened for list views.
	ClassID   *uuid.UUID `json:"class_id,omitempty"`
	ClassName *string    `json:"class,omitempty"`
	SectionID *uuid.UUID `json:"section_id,omitempty"`
	Section   *string    `json:"section,omitempty"`
	RollNo    *string    `json:"roll_no,omitempty"`

	Guardians []Guardian `json:"guardians,omitempty"`
}

type Guardian struct {
	ID         uuid.UUID  `json:"id"`
	StudentID  uuid.UUID  `json:"student_id"`
	UserID     *uuid.UUID `json:"user_id"`
	Relation   string     `json:"relation"`
	Name       string     `json:"name"`
	Phone      *string    `json:"phone"`
	Email      *string    `json:"email"`
	Occupation *string    `json:"occupation"`
	IsPrimary  bool       `json:"is_primary"`
}

type Enrollment struct {
	ID         uuid.UUID `json:"id"`
	StudentID  uuid.UUID `json:"student_id"`
	SessionID  uuid.UUID `json:"session_id"`
	ClassID    uuid.UUID `json:"class_id"`
	SectionID  uuid.UUID `json:"section_id"`
	RollNo     *string   `json:"roll_no"`
	Status     string    `json:"status"`
	EnrolledOn string    `json:"enrolled_on"`
}

// ─── requests ────────────────────────────────────────────────────────────────

type ListQuery struct {
	Search    string
	Status    string
	ClassID   *uuid.UUID
	SectionID *uuid.UUID
	SessionID *uuid.UUID
	Page      int
	PerPage   int
}

// AdmitRequest is the whole admission in one call: the student, their placement
// for the session, and their guardians. All three commit together — a student
// with no class, or with no contactable guardian, is not a state worth persisting.
type AdmitRequest struct {
	// Optional. Generated from the branch code and session when omitted, which is
	// what a front-desk admission does; imports always supply their own.
	AdmissionNo   string `json:"admission_no" binding:"omitempty,max=40"`
	AdmissionDate string `json:"admission_date"`

	FirstName   string `json:"first_name" binding:"required,min=1,max=100"`
	LastName    string `json:"last_name"  binding:"omitempty,max=100"`
	Gender      string `json:"gender"     binding:"omitempty,oneof=male female other"`
	DateOfBirth string `json:"date_of_birth"`
	BloodGroup  string `json:"blood_group"`
	Religion    string `json:"religion"`
	ApaarID     string `json:"apaar_id" binding:"omitempty,len=12"`
	Phone       string `json:"phone"    binding:"omitempty,min=10,max=15"`
	Email       string `json:"email"    binding:"omitempty,email"`
	Address     string `json:"address"`
	City        string `json:"city"`
	State       string `json:"state"`
	Pincode     string `json:"pincode"`

	CategoryID *uuid.UUID `json:"category_id"`
	HouseID    *uuid.UUID `json:"house_id"`
	BranchID   *uuid.UUID `json:"branch_id"`

	// Placement
	SessionID *uuid.UUID `json:"session_id"`
	ClassID   uuid.UUID  `json:"class_id"   binding:"required"`
	SectionID uuid.UUID  `json:"section_id" binding:"required"`
	RollNo    string     `json:"roll_no"`

	Guardians []GuardianRequest `json:"guardians" binding:"omitempty,dive"`
}

type GuardianRequest struct {
	Relation   string `json:"relation" binding:"required,oneof=father mother guardian"`
	Name       string `json:"name"     binding:"required,min=1,max=100"`
	Phone      string `json:"phone"    binding:"omitempty,min=10,max=15"`
	Email      string `json:"email"    binding:"omitempty,email"`
	Occupation string `json:"occupation"`
	IsPrimary  bool   `json:"is_primary"`
}

type UpdateRequest struct {
	FirstName   *string    `json:"first_name"`
	LastName    *string    `json:"last_name"`
	Gender      *string    `json:"gender" binding:"omitempty,oneof=male female other"`
	DateOfBirth *string    `json:"date_of_birth"`
	BloodGroup  *string    `json:"blood_group"`
	Religion    *string    `json:"religion"`
	ApaarID     *string    `json:"apaar_id"`
	Phone       *string    `json:"phone"`
	Email       *string    `json:"email" binding:"omitempty,email"`
	Address     *string    `json:"address"`
	City        *string    `json:"city"`
	CategoryID  *uuid.UUID `json:"category_id"`
	HouseID     *uuid.UUID `json:"house_id"`
	Status      *string    `json:"status" binding:"omitempty,oneof=active inactive alumni transferred left"`
}

// TransferRequest moves a student to a different section, optionally in a
// different class — a mid-year section change, not a promotion.
type TransferRequest struct {
	ClassID   uuid.UUID `json:"class_id"   binding:"required"`
	SectionID uuid.UUID `json:"section_id" binding:"required"`
	RollNo    string    `json:"roll_no"`
}
