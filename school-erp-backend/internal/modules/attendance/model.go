// Package attendance owns the daily register: who was in the room, and who was
// not.
//
// Three properties shape everything here.
//
//  1. It is keyed on the enrolment, never the student. A student's section can
//     change mid-year; their history must not.
//  2. It is re-markable. Teachers correct the register all day, and a correction
//     is an upsert on (date, enrolment, period) rather than a new row — so a
//     student can never be both present and absent for the same period.
//  3. It is calendar-aware. A percentage computed without holidays and weekly
//     offs is wrong, and it is wrong in the direction that upsets parents.
package attendance

import (
	"time"

	"github.com/google/uuid"
)

// StatusPresent and friends are the only values the CHECK constraint accepts.
const (
	StatusPresent = "present"
	StatusAbsent  = "absent"
	StatusLate    = "late"
	StatusHalfDay = "half_day"
	StatusLeave   = "leave"
	StatusExcused = "excused"
)

// PeriodWholeDay is the period number used in daily mode. Real periods are 1..n,
// so a school switching modes never collides with its own history.
const PeriodWholeDay = 0

type Settings struct {
	BranchID      uuid.UUID `json:"branch_id"`
	WeeklyOffs    []int16   `json:"weekly_offs"` // 0 = Sunday
	Mode          string    `json:"mode"`        // daily | period
	PeriodsPerDay int16     `json:"periods_per_day"`
	NotifyAbsent  bool      `json:"notify_absent"`
	NotifyAfter   string    `json:"notify_after"`
}

type Holiday struct {
	ID        uuid.UUID `json:"id"`
	BranchID  uuid.UUID `json:"branch_id"`
	Date      string    `json:"date"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	IsWorking bool      `json:"is_working"`
}

// RosterEntry is one row of the marking screen. Status is a pointer because
// "not marked yet" and "marked absent" are different facts, and collapsing them
// is how a school ends up reporting a full section absent on a day nobody
// opened the app.
type RosterEntry struct {
	EnrollmentID uuid.UUID  `json:"enrollment_id"`
	StudentID    uuid.UUID  `json:"student_id"`
	AdmissionNo  string     `json:"admission_no"`
	Name         string     `json:"name"`
	RollNo       *string    `json:"roll_no"`
	PhotoKey     *string    `json:"photo_key"`
	Status       *string    `json:"status"`
	Remarks      *string    `json:"remarks"`
	MarkedAt     *time.Time `json:"marked_at"`
}

type Roster struct {
	Date        string    `json:"date"`
	SectionID   uuid.UUID `json:"section_id"`
	ClassName   string    `json:"class_name"`
	SectionName string    `json:"section_name"`
	Period      int16     `json:"period"`
	Mode        string    `json:"mode"`
	// Closed days are still returned with the full roster so a school can mark a
	// makeup class, but the UI warns before it writes.
	IsClosed  bool          `json:"is_closed"`
	ClosedFor *string       `json:"closed_for"`
	Total     int           `json:"total"`
	Marked    int           `json:"marked"`
	Students  []RosterEntry `json:"students"`
}

type MarkEntry struct {
	EnrollmentID uuid.UUID `json:"enrollment_id" binding:"required"`
	Status       string    `json:"status"        binding:"required,oneof=present absent late half_day leave excused"`
	Remarks      string    `json:"remarks"       binding:"omitempty,max=200"`
}

type MarkRequest struct {
	SectionID uuid.UUID   `json:"section_id" binding:"required"`
	Date      string      `json:"date"       binding:"required,len=10"`
	Period    int16       `json:"period"     binding:"omitempty,min=0,max=16"`
	SubjectID *uuid.UUID  `json:"subject_id"`
	Source    string      `json:"source"     binding:"omitempty,oneof=web mobile"`
	Entries   []MarkEntry `json:"entries"    binding:"required,min=1,dive"`
}

type MarkResult struct {
	Date   string `json:"date"`
	Period int16  `json:"period"`
	Marked int    `json:"marked"`
	Absent int    `json:"absent"`
	// Entries naming an enrolment that is not in this section are dropped rather
	// than failing the batch — a stale roster on a teacher's phone should not
	// block the other 39 students being marked.
	Skipped int `json:"skipped"`
}

// StudentSummary is one row of the section report: the numbers a class teacher
// reads out at a PTM.
type StudentSummary struct {
	StudentID  uuid.UUID `json:"student_id"`
	Name       string    `json:"name"`
	RollNo     *string   `json:"roll_no"`
	Present    int       `json:"present"`
	Absent     int       `json:"absent"`
	Late       int       `json:"late"`
	Leave      int       `json:"leave"`
	Working    int       `json:"working_days"`
	Percentage float64   `json:"percentage"`
}

// DayMark is one cell of a student's attendance calendar.
type DayMark struct {
	Date    string  `json:"date"`
	Period  int16   `json:"period"`
	Status  string  `json:"status"`
	Subject *string `json:"subject"`
	Remarks *string `json:"remarks"`
}

type StudentAttendance struct {
	StudentID  uuid.UUID `json:"student_id"`
	Name       string    `json:"name"`
	From       string    `json:"from"`
	To         string    `json:"to"`
	Present    int       `json:"present"`
	Absent     int       `json:"absent"`
	Late       int       `json:"late"`
	Leave      int       `json:"leave"`
	Working    int       `json:"working_days"`
	Percentage float64   `json:"percentage"`
	Days       []DayMark `json:"days"`
}

// ─── staff ───────────────────────────────────────────────────────────────────

type StaffEntry struct {
	StaffID      uuid.UUID `json:"staff_id"`
	EmployeeCode string    `json:"employee_code"`
	Name         string    `json:"name"`
	Designation  *string   `json:"designation"`
	Status       *string   `json:"status"`
	CheckIn      *string   `json:"check_in"`
	CheckOut     *string   `json:"check_out"`
	Remarks      *string   `json:"remarks"`
}

type StaffMarkEntry struct {
	StaffID  uuid.UUID `json:"staff_id" binding:"required"`
	Status   string    `json:"status"   binding:"required,oneof=present absent late half_day leave on_duty holiday"`
	CheckIn  string    `json:"check_in"`
	CheckOut string    `json:"check_out"`
	Remarks  string    `json:"remarks"`
}

type StaffMarkRequest struct {
	Date    string           `json:"date"    binding:"required,len=10"`
	Entries []StaffMarkEntry `json:"entries" binding:"required,min=1,dive"`
}

type HolidayRequest struct {
	Date      string     `json:"date" binding:"required,len=10"`
	Name      string     `json:"name" binding:"required,min=1,max=120"`
	Type      string     `json:"type" binding:"omitempty,oneof=holiday weekly_off exam event vacation"`
	IsWorking bool       `json:"is_working"`
	BranchID  *uuid.UUID `json:"branch_id"`
}

// sectionInfo is internal: what the service needs to authorise a section before
// it will read or write its register.
type sectionInfo struct {
	SectionID   uuid.UUID
	ClassID     uuid.UUID
	BranchID    uuid.UUID
	SessionID   uuid.UUID
	ClassName   string
	SectionName string
}
