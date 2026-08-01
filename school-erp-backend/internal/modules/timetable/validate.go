// Package timetable answers "who is teaching what, when".
//
// It comes first in R4 because substitution, exams and the teacher app all key
// off that answer. Build any of them on a timetable kept in a spreadsheet and
// you get three modules that disagree with the spreadsheet and with each other.
//
// The three clashes a timetable can contain — a section, a teacher or a room
// double-booked — are refused by unique indexes in the database, not here. A
// timetable is edited by several people at once in the week before term starts,
// and two concurrent writes that each pass an application-side check will both
// commit.
//
// What *is* here is the arithmetic the database cannot express: whether the
// periods of one schedule overlap each other, and what a week actually contains.
package timetable

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Weekday is ISO-8601: 1 = Monday … 7 = Sunday.
//
// Matching Postgres EXTRACT(ISODOW) means a date maps to its schedule without a
// lookup table of our own invention, and it is the numbering the rest of the
// world uses. Go's time.Weekday is Sunday=0, which is the one convention worth
// converting away from at the boundary rather than living with.
type Weekday int

const (
	Monday Weekday = iota + 1
	Tuesday
	Wednesday
	Thursday
	Friday
	Saturday
	Sunday
)

var weekdayNames = map[Weekday]string{
	Monday: "Monday", Tuesday: "Tuesday", Wednesday: "Wednesday",
	Thursday: "Thursday", Friday: "Friday", Saturday: "Saturday", Sunday: "Sunday",
}

func (d Weekday) String() string {
	if n, ok := weekdayNames[d]; ok {
		return n
	}
	return fmt.Sprintf("day %d", int(d))
}

func (d Weekday) Valid() bool { return d >= Monday && d <= Sunday }

var (
	ErrNoPeriods      = errors.New("a bell schedule needs at least one period")
	ErrPeriodOverlap  = errors.New("two periods overlap")
	ErrPeriodOrder    = errors.New("a period must end after it starts")
	ErrPeriodSequence = errors.New("two periods share a sequence number")
	ErrNoTeaching     = errors.New("a bell schedule needs at least one teaching period")
	ErrBadTime        = errors.New("times must look like 08:40")
)

// PeriodInput is one row of a schedule being validated, before it is written.
type PeriodInput struct {
	Sequence int
	Name     string
	StartsAt string // "08:40"
	EndsAt   string
	Kind     string
}

// ValidateSchedule checks the periods of one day hang together.
//
// The database enforces `ends_at > starts_at` per row and uniqueness of sequence
// and name, but it cannot see *across* rows: nothing at the row level notices
// that Period 3 runs 09:20–10:00 while Period 4 starts at 09:40. That produces a
// schedule which is individually valid everywhere and impossible as a day, and it
// is exactly the mistake a person makes typing eleven rows of times.
//
// Overlap is checked in minutes-since-midnight, so it is integer comparison
// rather than time parsing at every step.
func ValidateSchedule(periods []PeriodInput) error {
	if len(periods) == 0 {
		return ErrNoPeriods
	}

	type span struct {
		start, end int
		name       string
	}
	spans := make([]span, 0, len(periods))
	seenSeq := make(map[int]string, len(periods))
	teaching := 0

	for _, p := range periods {
		start, err := ParseClock(p.StartsAt)
		if err != nil {
			return fmt.Errorf("%s: %w", p.Name, err)
		}
		end, err := ParseClock(p.EndsAt)
		if err != nil {
			return fmt.Errorf("%s: %w", p.Name, err)
		}
		if end <= start {
			return fmt.Errorf("%w: %s runs %s to %s", ErrPeriodOrder, p.Name, p.StartsAt, p.EndsAt)
		}
		if other, dup := seenSeq[p.Sequence]; dup {
			return fmt.Errorf("%w: %s and %s are both number %d",
				ErrPeriodSequence, other, p.Name, p.Sequence)
		}
		seenSeq[p.Sequence] = p.Name

		if p.Kind == "teaching" {
			teaching++
		}
		spans = append(spans, span{start: start, end: end, name: p.Name})
	}

	// A day with no teaching period is a data-entry mistake, not a school
	// holiday — holidays are the absence of a working_days row.
	if teaching == 0 {
		return ErrNoTeaching
	}

	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end < spans[j].end
	})

	for i := 1; i < len(spans); i++ {
		// Touching is fine and normal: Period 1 ends at 08:40 and Period 2 starts
		// at 08:40. Only a genuine overlap is refused.
		if spans[i].start < spans[i-1].end {
			return fmt.Errorf("%w: %s and %s", ErrPeriodOverlap, spans[i-1].name, spans[i].name)
		}
	}
	return nil
}

// ParseClock reads "08:40" or "08:40:00" into minutes since midnight.
//
// Deliberately strict. A schedule is typed once a year by somebody in a hurry,
// and "8.40" or "0840" silently becoming a valid time is how a bell rings at the
// wrong moment for a term.
func ParseClock(s string) (int, error) {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, ":")
	if len(parts) != 2 && len(parts) != 3 {
		return 0, fmt.Errorf("%w: got %q", ErrBadTime, s)
	}
	if len(parts[0]) != 2 || len(parts[1]) != 2 {
		return 0, fmt.Errorf("%w: got %q", ErrBadTime, s)
	}

	h, err := atoi2(parts[0])
	if err != nil || h > 23 {
		return 0, fmt.Errorf("%w: got %q", ErrBadTime, s)
	}
	m, err := atoi2(parts[1])
	if err != nil || m > 59 {
		return 0, fmt.Errorf("%w: got %q", ErrBadTime, s)
	}
	if len(parts) == 3 {
		sec, err := atoi2(parts[2])
		if err != nil || sec > 59 {
			return 0, fmt.Errorf("%w: got %q", ErrBadTime, s)
		}
	}
	return h*60 + m, nil
}

func atoi2(s string) (int, error) {
	if len(s) != 2 || s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' {
		return 0, ErrBadTime
	}
	return int(s[0]-'0')*10 + int(s[1]-'0'), nil
}

// FormatClock renders minutes since midnight back to "08:40".
func FormatClock(minutes int) string {
	return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60)
}

// ─── load ────────────────────────────────────────────────────────────────────

// Load is how many periods somebody teaches, and it is the number a head of
// department actually argues about.
type Load struct {
	TeacherID   string `json:"teacher_id"`
	TeacherName string `json:"teacher_name"`
	Periods     int    `json:"periods"`
	// Free periods across the week — what makes somebody a candidate for a
	// substitution in R4's later stage.
	Free int `json:"free_periods"`
}

// SummariseLoad counts each teacher's week from the slots themselves.
//
// Derived rather than stored: a maintained counter would drift the first time a
// slot was edited by anything that forgot to update it, and this is cheap — a
// school's whole timetable is a few thousand rows.
func SummariseLoad(assigned map[string]int, names map[string]string, teachingSlotsPerWeek int) []Load {
	out := make([]Load, 0, len(names))
	for id, name := range names {
		n := assigned[id]
		free := teachingSlotsPerWeek - n
		if free < 0 {
			free = 0
		}
		out = append(out, Load{TeacherID: id, TeacherName: name, Periods: n, Free: free})
	}
	// Busiest first: the question is always "who is overloaded", never "who is
	// alphabetically first".
	sort.Slice(out, func(i, j int) bool {
		if out[i].Periods != out[j].Periods {
			return out[i].Periods > out[j].Periods
		}
		return out[i].TeacherName < out[j].TeacherName
	})
	return out
}
