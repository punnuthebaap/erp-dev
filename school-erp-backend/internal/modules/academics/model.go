// Package academics owns the structure a school teaches through: classes,
// sections, subjects and the mapping between them.
//
// Classes belong to a (branch, session) pair, not to the school. That is what
// lets a school restructure — split a class, add a section, drop an elective —
// without rewriting last year's records.
package academics

import (
	"time"

	"github.com/google/uuid"
)

type Class struct {
	ID        uuid.UUID `json:"id"`
	BranchID  uuid.UUID `json:"branch_id"`
	SessionID uuid.UUID `json:"session_id"`
	Name      string    `json:"name"`
	Level     int       `json:"level"`
	CreatedAt time.Time `json:"created_at"`

	// Populated on list views so the UI does not need a second round trip.
	Sections     []Section `json:"sections,omitempty"`
	StudentCount int       `json:"student_count"`
}

type Section struct {
	ID             uuid.UUID  `json:"id"`
	ClassID        uuid.UUID  `json:"class_id"`
	Name           string     `json:"name"`
	Capacity       *int       `json:"capacity"`
	ClassTeacherID *uuid.UUID `json:"class_teacher_id"`
	ClassTeacher   *string    `json:"class_teacher,omitempty"`
	Room           *string    `json:"room"`
	StudentCount   int        `json:"student_count"`
	CreatedAt      time.Time  `json:"created_at"`
}

type Subject struct {
	ID        uuid.UUID `json:"id"`
	BranchID  uuid.UUID `json:"branch_id"`
	Code      string    `json:"code"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	IsGraded  bool      `json:"is_graded"`
	CreatedAt time.Time `json:"created_at"`
}

// ─── requests ────────────────────────────────────────────────────────────────

type CreateClassRequest struct {
	Name string `json:"name"  binding:"required,min=1,max=50"`
	// Numeric ordering so promotion is arithmetic rather than a Roman-numeral
	// lookup. Pre-primary is allowed to go negative: Nursery -2, LKG -1, UKG 0.
	Level     int        `json:"level"      binding:"required,min=-5,max=15"`
	BranchID  *uuid.UUID `json:"branch_id"`
	SessionID *uuid.UUID `json:"session_id"`
	// Convenience: create sections in the same call, since nobody wants a class
	// with no sections.
	Sections []CreateSectionRequest `json:"sections"`
}

type CreateSectionRequest struct {
	Name           string     `json:"name"     binding:"required,min=1,max=20"`
	Capacity       *int       `json:"capacity" binding:"omitempty,min=1,max=200"`
	ClassTeacherID *uuid.UUID `json:"class_teacher_id"`
	Room           string     `json:"room"`
}

type CreateSubjectRequest struct {
	Code     string     `json:"code" binding:"required,min=1,max=20"`
	Name     string     `json:"name" binding:"required,min=1,max=100"`
	Type     string     `json:"type" binding:"omitempty,oneof=core elective co_scholastic language"`
	IsGraded *bool      `json:"is_graded"`
	BranchID *uuid.UUID `json:"branch_id"`
}

type AssignSubjectRequest struct {
	SubjectID  uuid.UUID  `json:"subject_id" binding:"required"`
	TeacherID  *uuid.UUID `json:"teacher_id"`
	SectionID  *uuid.UUID `json:"section_id"`
	IsOptional bool       `json:"is_optional"`
}
