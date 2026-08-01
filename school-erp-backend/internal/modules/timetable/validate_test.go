package timetable

import (
	"errors"
	"strings"
	"testing"
)

func period(seq int, name, start, end, kind string) PeriodInput {
	return PeriodInput{Sequence: seq, Name: name, StartsAt: start, EndsAt: end, Kind: kind}
}

// A realistic Indian school day, which is what this has to accept without
// complaint.
func regularDay() []PeriodInput {
	return []PeriodInput{
		period(1, "Assembly", "07:45", "08:00", "assembly"),
		period(2, "Period 1", "08:00", "08:40", "teaching"),
		period(3, "Period 2", "08:40", "09:20", "teaching"),
		period(4, "Period 3", "09:20", "10:00", "teaching"),
		period(5, "Short Break", "10:00", "10:15", "break"),
		period(6, "Period 4", "10:15", "10:55", "teaching"),
		period(7, "Lunch", "10:55", "11:30", "break"),
		period(8, "Period 5", "11:30", "12:10", "teaching"),
	}
}

func TestValidateScheduleAcceptsARealDay(t *testing.T) {
	if err := ValidateSchedule(regularDay()); err != nil {
		t.Fatalf("a normal school day must validate: %v", err)
	}
}

// Back-to-back periods are the norm, not an overlap. Getting this wrong would
// reject every schedule ever entered.
func TestValidateScheduleAllowsTouchingPeriods(t *testing.T) {
	in := []PeriodInput{
		period(1, "Period 1", "08:00", "08:40", "teaching"),
		period(2, "Period 2", "08:40", "09:20", "teaching"),
	}
	if err := ValidateSchedule(in); err != nil {
		t.Errorf("08:40–08:40 is a handover, not an overlap: %v", err)
	}
}

// The mistake this whole function exists for: every row individually valid, the
// day as a whole impossible. No row-level CHECK can see it.
func TestValidateScheduleCatchesOverlap(t *testing.T) {
	in := []PeriodInput{
		period(1, "Period 1", "08:00", "08:40", "teaching"),
		period(2, "Period 2", "08:30", "09:10", "teaching"),
	}
	err := ValidateSchedule(in)
	if !errors.Is(err, ErrPeriodOverlap) {
		t.Fatalf("err = %v, want ErrPeriodOverlap", err)
	}
	// Both names must appear, or the person cannot find the two rows to fix.
	if !strings.Contains(err.Error(), "Period 1") || !strings.Contains(err.Error(), "Period 2") {
		t.Errorf("the error should name both periods, got %q", err)
	}
}

// Rows can arrive in any order — a UI that appends a period puts it last even if
// it belongs at 07:00. Sorting before comparing is what makes that safe.
func TestValidateScheduleCatchesOverlapRegardlessOfOrder(t *testing.T) {
	in := []PeriodInput{
		period(3, "Period 3", "09:00", "09:40", "teaching"),
		period(1, "Period 1", "08:00", "08:40", "teaching"),
		period(2, "Period 2", "08:20", "09:10", "teaching"),
	}
	if err := ValidateSchedule(in); !errors.Is(err, ErrPeriodOverlap) {
		t.Errorf("err = %v, want ErrPeriodOverlap", err)
	}
}

// A period fully inside another — a lab inside a double period, typed by mistake.
func TestValidateScheduleCatchesContainedPeriod(t *testing.T) {
	in := []PeriodInput{
		period(1, "Double", "08:00", "09:20", "teaching"),
		period(2, "Lab", "08:30", "08:50", "teaching"),
	}
	if err := ValidateSchedule(in); !errors.Is(err, ErrPeriodOverlap) {
		t.Errorf("err = %v, want ErrPeriodOverlap", err)
	}
}

func TestValidateScheduleRejectsBackwardsPeriod(t *testing.T) {
	in := []PeriodInput{period(1, "Period 1", "09:00", "08:00", "teaching")}
	if err := ValidateSchedule(in); !errors.Is(err, ErrPeriodOrder) {
		t.Errorf("err = %v, want ErrPeriodOrder", err)
	}
}

func TestValidateScheduleRejectsDuplicateSequence(t *testing.T) {
	in := []PeriodInput{
		period(1, "Period 1", "08:00", "08:40", "teaching"),
		period(1, "Period 2", "08:40", "09:20", "teaching"),
	}
	err := ValidateSchedule(in)
	if !errors.Is(err, ErrPeriodSequence) {
		t.Fatalf("err = %v, want ErrPeriodSequence", err)
	}
	if !strings.Contains(err.Error(), "Period 1") {
		t.Errorf("the error should name the clashing periods, got %q", err)
	}
}

func TestValidateScheduleRejectsEmpty(t *testing.T) {
	if err := ValidateSchedule(nil); !errors.Is(err, ErrNoPeriods) {
		t.Errorf("err = %v, want ErrNoPeriods", err)
	}
}

// A day of nothing but breaks is a typo. A real holiday is the absence of a
// working_days row, not a schedule with no lessons in it.
func TestValidateScheduleRejectsADayWithNoTeaching(t *testing.T) {
	in := []PeriodInput{
		period(1, "Assembly", "08:00", "08:30", "assembly"),
		period(2, "Lunch", "08:30", "09:00", "break"),
	}
	if err := ValidateSchedule(in); !errors.Is(err, ErrNoTeaching) {
		t.Errorf("err = %v, want ErrNoTeaching", err)
	}
}

// ─── clock parsing ───────────────────────────────────────────────────────────

func TestParseClock(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"00:00", 0},
		{"08:40", 520},
		{"13:30", 810},
		{"23:59", 1439},
		{"08:40:00", 520}, // Postgres renders a time as HH:MM:SS
		{" 08:40 ", 520},  // trimmed, since a form field carries whitespace
	}
	for _, c := range cases {
		got, err := ParseClock(c.in)
		if err != nil {
			t.Errorf("ParseClock(%q): %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("ParseClock(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

// Strict on purpose: a schedule is typed once a year, and a value that silently
// parses to the wrong thing rings a bell at the wrong time for a whole term.
func TestParseClockRejectsSloppyInput(t *testing.T) {
	for _, in := range []string{"", "8:40", "0840", "8.40", "08:60", "24:00", "aa:bb", "08", "08:40:xx", "08:4"} {
		if _, err := ParseClock(in); err == nil {
			t.Errorf("ParseClock(%q) should have been refused", in)
		}
	}
}

func TestFormatClockRoundTrips(t *testing.T) {
	for _, in := range []string{"00:00", "08:40", "13:30", "23:59"} {
		m, err := ParseClock(in)
		if err != nil {
			t.Fatalf("ParseClock(%q): %v", in, err)
		}
		if got := FormatClock(m); got != in {
			t.Errorf("round trip of %q gave %q", in, got)
		}
	}
}

// ─── weekdays ────────────────────────────────────────────────────────────────

// ISO-8601, matching Postgres EXTRACT(ISODOW). Getting this off by one shifts a
// whole school's week, so it is worth an explicit test rather than a comment.
func TestWeekdayNumbering(t *testing.T) {
	if Monday != 1 || Sunday != 7 {
		t.Fatalf("Monday=%d Sunday=%d, want 1 and 7 (ISO-8601)", Monday, Sunday)
	}
	if Saturday.String() != "Saturday" {
		t.Errorf("Saturday.String() = %q", Saturday.String())
	}
	for _, d := range []Weekday{0, 8, -1} {
		if d.Valid() {
			t.Errorf("Weekday(%d) should not be valid", int(d))
		}
	}
	if !Monday.Valid() || !Sunday.Valid() {
		t.Error("Monday and Sunday must both be valid")
	}
}

// ─── load ────────────────────────────────────────────────────────────────────

func TestSummariseLoadOrdersByBusiest(t *testing.T) {
	names := map[string]string{"a": "Asha", "b": "Bimal", "c": "Chandra"}
	assigned := map[string]int{"a": 12, "b": 30, "c": 12}

	got := SummariseLoad(assigned, names, 40)

	if got[0].TeacherName != "Bimal" || got[0].Periods != 30 {
		t.Fatalf("busiest first: got %+v", got[0])
	}
	// Ties broken by name so the list does not reshuffle between refreshes.
	if got[1].TeacherName != "Asha" || got[2].TeacherName != "Chandra" {
		t.Errorf("ties should be broken by name, got %s then %s",
			got[1].TeacherName, got[2].TeacherName)
	}
	if got[0].Free != 10 {
		t.Errorf("free = %d, want 10", got[0].Free)
	}
}

// A teacher scheduled beyond the week's capacity is a real state (a schedule
// edited after the timetable was built). Free must not go negative and turn a
// substitution search into nonsense.
func TestSummariseLoadNeverReportsNegativeFree(t *testing.T) {
	got := SummariseLoad(map[string]int{"a": 50}, map[string]string{"a": "Asha"}, 40)
	if got[0].Free != 0 {
		t.Errorf("free = %d, want 0", got[0].Free)
	}
}

func TestSummariseLoadIncludesTeachersWithNoSlots(t *testing.T) {
	got := SummariseLoad(map[string]int{}, map[string]string{"a": "Asha"}, 40)
	if len(got) != 1 || got[0].Periods != 0 || got[0].Free != 40 {
		t.Errorf("a teacher with an empty timetable must still appear: %+v", got)
	}
}
