package timetable

import (
	"time"

	"github.com/google/uuid"
)

// Schedule is a named shape for a day: "Regular", "Half Day", "Exam Day".
type Schedule struct {
	ID        uuid.UUID `json:"id"`
	BranchID  uuid.UUID `json:"branch_id"`
	SessionID uuid.UUID `json:"session_id"`
	Name      string    `json:"name"`
	IsDefault bool      `json:"is_default"`
	Periods   []Period  `json:"periods,omitempty"`
	// Which weekdays run this schedule, so a screen can show "Mon–Fri" without a
	// second request.
	Days      []int     `json:"days,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type Period struct {
	ID         uuid.UUID `json:"id"`
	ScheduleID uuid.UUID `json:"schedule_id"`
	Sequence   int       `json:"sequence"`
	Name       string    `json:"name"`
	StartsAt   string    `json:"starts_at"` // "08:40"
	EndsAt     string    `json:"ends_at"`
	Kind       string    `json:"kind"` // teaching | break | assembly | activity
}

// IsTeaching is the only distinction the timetable acts on; the rest is labelling.
func (p Period) IsTeaching() bool { return p.Kind == "teaching" }

// WorkingDay maps one weekday to the schedule it runs. A weekday with no row is
// not a working day, which is how five-day, six-day and alternate-Saturday
// schools are one table rather than three special cases.
type WorkingDay struct {
	DayOfWeek    int       `json:"day_of_week"`
	DayName      string    `json:"day_name"`
	ScheduleID   uuid.UUID `json:"schedule_id"`
	ScheduleName string    `json:"schedule_name"`
}

// Slot is one lesson: a section, in a period, on a weekday.
type Slot struct {
	ID          uuid.UUID  `json:"id"`
	BranchID    uuid.UUID  `json:"branch_id"`
	SessionID   uuid.UUID  `json:"session_id"`
	SectionID   uuid.UUID  `json:"section_id"`
	ClassName   string     `json:"class_name,omitempty"`
	SectionName string     `json:"section_name,omitempty"`
	DayOfWeek   int        `json:"day_of_week"`
	PeriodID    uuid.UUID  `json:"period_id"`
	PeriodName  string     `json:"period_name,omitempty"`
	Sequence    int        `json:"period_sequence,omitempty"`
	StartsAt    string     `json:"starts_at,omitempty"`
	EndsAt      string     `json:"ends_at,omitempty"`
	SubjectID   uuid.UUID  `json:"subject_id"`
	SubjectCode string     `json:"subject_code,omitempty"`
	SubjectName string     `json:"subject_name,omitempty"`
	TeacherID   *uuid.UUID `json:"teacher_id,omitempty"`
	TeacherName string     `json:"teacher_name,omitempty"`
	Room        string     `json:"room,omitempty"`
}

// Grid is a timetable as it is actually read: a wall chart.
//
// Periods down one axis and days across the other, with the slots placed into
// it. Assembled server-side because every client would otherwise reimplement the
// same pivot, and they would disagree about what an empty cell means.
type Grid struct {
	Title string `json:"title"`
	// The weekdays this grid covers, in order — only the ones the school works.
	Days []WorkingDay `json:"days"`
	Rows []GridRow    `json:"rows"`
}

// GridRow is one period across the week. Cells is indexed to match Grid.Days.
type GridRow struct {
	Period Period `json:"period"`
	// A null cell is a free period, which is a different thing from a break —
	// breaks are periods with a non-teaching kind and no cells at all.
	Cells []*Slot `json:"cells"`
}

// ─── requests ────────────────────────────────────────────────────────────────

type ScheduleRequest struct {
	BranchID  *uuid.UUID      `json:"branch_id"`
	SessionID *uuid.UUID      `json:"session_id"`
	Name      string          `json:"name" binding:"required,min=1,max=60"`
	IsDefault bool            `json:"is_default"`
	Periods   []PeriodRequest `json:"periods"`
}

type PeriodRequest struct {
	Sequence int    `json:"sequence" binding:"required,min=1"`
	Name     string `json:"name"     binding:"required,min=1,max=40"`
	StartsAt string `json:"starts_at" binding:"required"`
	EndsAt   string `json:"ends_at"   binding:"required"`
	Kind     string `json:"kind"`
}

type WorkingDayRequest struct {
	DayOfWeek int `json:"day_of_week" binding:"required,min=1,max=7"`
	// Null clears the day — that is how a school drops Saturday.
	ScheduleID *uuid.UUID `json:"schedule_id"`
	BranchID   *uuid.UUID `json:"branch_id"`
	SessionID  *uuid.UUID `json:"session_id"`
}

type SlotRequest struct {
	SectionID uuid.UUID  `json:"section_id" binding:"required"`
	DayOfWeek int        `json:"day_of_week" binding:"required,min=1,max=7"`
	PeriodID  uuid.UUID  `json:"period_id"  binding:"required"`
	SubjectID uuid.UUID  `json:"subject_id" binding:"required"`
	TeacherID *uuid.UUID `json:"teacher_id"`
	Room      string     `json:"room"`
}
