package timetable

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/httpx"
)

type Service struct{ repo *Repository }

func NewService(r *Repository) *Service { return &Service{repo: r} }

var errNoSession = httpx.NewError(http.StatusConflict, "no_active_session",
	"No academic session is active. Create one before building a timetable.")

func activeSession(ctx context.Context, tx pgx.Tx) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM academic_sessions WHERE is_active`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, errNoSession
	}
	return id, err
}

func sessionOr(ctx context.Context, tx pgx.Tx, given *uuid.UUID) (uuid.UUID, error) {
	if given != nil {
		return *given, nil
	}
	return activeSession(ctx, tx)
}

// ─── schedules ───────────────────────────────────────────────────────────────

func (s *Service) Schedules(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, sessionID *uuid.UUID) ([]Schedule, error) {
	sid, err := sessionOr(ctx, tx, sessionID)
	if err != nil {
		return nil, err
	}
	return s.repo.ListSchedules(ctx, tx, httpx.BranchFilter(actor, "timetable.read"), sid)
}

func (s *Service) CreateSchedule(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req ScheduleRequest) (*Schedule, error) {
	branchID, err := httpx.ResolveWriteBranch(ctx, tx, actor, req.BranchID, "timetable.manage")
	if err != nil {
		return nil, err
	}
	sid, err := sessionOr(ctx, tx, req.SessionID)
	if err != nil {
		return nil, err
	}
	if err := validate(req.Periods); err != nil {
		return nil, err
	}

	id, err := s.repo.CreateSchedule(ctx, tx, branchID, sid, req)
	if err != nil {
		if strings.Contains(err.Error(), "bell_schedules_name_uniq") {
			return nil, httpx.NewError(http.StatusConflict, "name_taken",
				"A bell schedule with this name already exists for this session")
		}
		return nil, err
	}
	if err := s.repo.ReplacePeriods(ctx, tx, id, req.Periods); err != nil {
		return nil, periodWriteError(err)
	}
	return s.repo.GetSchedule(ctx, tx, id, nil)
}

// UpdatePeriods rewrites a schedule's day.
//
// Refused once lessons hang off it. bell_periods cascades into timetable_slots,
// so replacing the periods of a schedule already in use would silently delete a
// term's timetable — the sort of thing discovered on a Monday. A school
// genuinely changing its bell times mid-year makes a new schedule and moves the
// week onto it, which keeps the old timetable answerable.
func (s *Service) UpdatePeriods(ctx context.Context, tx pgx.Tx, actor *httpx.Actor,
	id uuid.UUID, periods []PeriodRequest) (*Schedule, error) {

	if _, err := s.schedule(ctx, tx, actor, id, "timetable.manage"); err != nil {
		return nil, err
	}
	if err := validate(periods); err != nil {
		return nil, err
	}

	used, err := s.repo.SlotsUsingSchedule(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if used > 0 {
		return nil, httpx.NewError(http.StatusConflict, "schedule_in_use",
			fmt.Sprintf("%s scheduled against these periods. Changing them would delete those lessons — create a new bell schedule instead.",
				lessons(used)))
	}

	if err := s.repo.ReplacePeriods(ctx, tx, id, periods); err != nil {
		return nil, periodWriteError(err)
	}
	return s.repo.GetSchedule(ctx, tx, id, nil)
}

func (s *Service) DeleteSchedule(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID) error {
	if _, err := s.schedule(ctx, tx, actor, id, "timetable.manage"); err != nil {
		return err
	}
	used, err := s.repo.SlotsUsingSchedule(ctx, tx, id)
	if err != nil {
		return err
	}
	if used > 0 {
		return httpx.NewError(http.StatusConflict, "schedule_in_use",
			fmt.Sprintf("%s scheduled against this bell schedule", lessons(used)))
	}
	if err := s.repo.DeleteSchedule(ctx, tx, id); err != nil {
		if errors.Is(err, ErrNotFound) {
			return httpx.ErrNotFound
		}
		// A schedule still mapped to a weekday is referenced by working_days with
		// ON DELETE RESTRICT.
		if strings.Contains(err.Error(), "working_days") {
			return httpx.NewError(http.StatusConflict, "schedule_in_use",
				"This bell schedule is still assigned to a weekday. Clear the day first.")
		}
		return err
	}
	return nil
}

// lessons pluralises a count for a message a person reads. "1 lessons are"
// reads as carelessness, and these messages are the whole interface somebody has
// when the system refuses their edit.
func lessons(n int) string {
	if n == 1 {
		return "1 lesson is"
	}
	return fmt.Sprintf("%d lessons are", n)
}

func (s *Service) schedule(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID, perm httpx.PermissionCode) (*Schedule, error) {
	out, err := s.repo.GetSchedule(ctx, tx, id, httpx.BranchFilter(actor, perm))
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	return out, err
}

// validate runs the pure checks the database cannot express — chiefly that the
// periods of one day do not overlap each other.
func validate(periods []PeriodRequest) error {
	in := make([]PeriodInput, 0, len(periods))
	for _, p := range periods {
		kind := p.Kind
		if kind == "" {
			kind = "teaching"
		}
		in = append(in, PeriodInput{
			Sequence: p.Sequence, Name: p.Name,
			StartsAt: p.StartsAt, EndsAt: p.EndsAt, Kind: kind,
		})
	}
	if err := ValidateSchedule(in); err != nil {
		return httpx.Invalid(err.Error(), map[string]string{"periods": "invalid"})
	}
	return nil
}

func periodWriteError(err error) error {
	switch {
	case strings.Contains(err.Error(), "bell_periods_name_uniq"):
		return httpx.Invalid("Two periods share a name", map[string]string{"periods": "duplicate_name"})
	case strings.Contains(err.Error(), "bell_periods_seq_uniq"):
		return httpx.Invalid("Two periods share a number", map[string]string{"periods": "duplicate_sequence"})
	case strings.Contains(err.Error(), "invalid input syntax for type time"):
		return httpx.Invalid("Times must look like 08:40", map[string]string{"periods": "bad_time"})
	}
	return err
}

// ─── the working week ────────────────────────────────────────────────────────

func (s *Service) WorkingWeek(ctx context.Context, tx pgx.Tx, actor *httpx.Actor,
	branchID, sessionID *uuid.UUID) ([]WorkingDay, error) {

	id, err := httpx.ResolveWriteBranch(ctx, tx, actor, branchID, "timetable.read")
	if err != nil {
		return nil, err
	}
	sid, err := sessionOr(ctx, tx, sessionID)
	if err != nil {
		return nil, err
	}
	return s.repo.WorkingWeek(ctx, tx, id, sid)
}

// SetWorkingDay assigns a schedule to a weekday, or clears the day.
func (s *Service) SetWorkingDay(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req WorkingDayRequest) ([]WorkingDay, error) {
	branchID, err := httpx.ResolveWriteBranch(ctx, tx, actor, req.BranchID, "timetable.manage")
	if err != nil {
		return nil, err
	}
	sid, err := sessionOr(ctx, tx, req.SessionID)
	if err != nil {
		return nil, err
	}
	if !Weekday(req.DayOfWeek).Valid() {
		return nil, httpx.Invalid("day_of_week must be 1 (Monday) to 7 (Sunday)",
			map[string]string{"day_of_week": "out_of_range"})
	}

	// Clearing or re-pointing a day that already has lessons would leave slots
	// whose period belongs to a schedule the day no longer runs — a state the
	// slot trigger refuses on the next edit, which would strand them.
	n, err := s.repo.SlotsOnDay(ctx, tx, branchID, sid, req.DayOfWeek)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, httpx.NewError(http.StatusConflict, "day_has_lessons",
			fmt.Sprintf("%s already has %s scheduled. Clear them before changing the day's bell schedule.",
				Weekday(req.DayOfWeek), lessons(n)))
	}

	if req.ScheduleID != nil {
		sch, err := s.repo.GetSchedule(ctx, tx, *req.ScheduleID, &branchID)
		if errors.Is(err, ErrNotFound) {
			return nil, httpx.Invalid("Unknown bell schedule for this branch",
				map[string]string{"schedule_id": "not_found"})
		}
		if err != nil {
			return nil, err
		}
		if sch.SessionID != sid {
			return nil, httpx.Invalid("That bell schedule belongs to a different session",
				map[string]string{"schedule_id": "wrong_session"})
		}
	}

	if err := s.repo.SetWorkingDay(ctx, tx, branchID, sid, req.DayOfWeek, req.ScheduleID); err != nil {
		return nil, err
	}
	return s.repo.WorkingWeek(ctx, tx, branchID, sid)
}

// ─── the timetable ───────────────────────────────────────────────────────────

// SectionGrid is the wall chart for one section.
func (s *Service) SectionGrid(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, sectionID uuid.UUID) (*Grid, error) {
	if err := s.assertSectionVisible(ctx, tx, actor, sectionID); err != nil {
		return nil, err
	}
	label, branchID, err := s.repo.SectionLabel(ctx, tx, sectionID)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if scoped := httpx.BranchFilter(actor, "timetable.read"); scoped != nil && *scoped != branchID {
		return nil, httpx.ErrNotFound
	}

	sid, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}
	slots, err := s.repo.SectionSlots(ctx, tx, sectionID)
	if err != nil {
		return nil, err
	}
	return s.buildGrid(ctx, tx, branchID, sid, label, slots)
}

// TeacherGrid is one teacher's week — the screen that makes the app worth
// opening for the people whose adoption everything else depends on.
func (s *Service) TeacherGrid(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, teacherID *uuid.UUID) (*Grid, error) {
	id := teacherID
	if id == nil {
		// "My timetable": resolve the staff row from the login rather than making
		// a teacher know their own staff id.
		mine, err := s.repo.StaffIDForUser(ctx, tx, actor.UserID)
		if errors.Is(err, ErrNotFound) {
			return nil, httpx.NewError(http.StatusConflict, "not_staff",
				"This login is not linked to a staff record")
		}
		if err != nil {
			return nil, err
		}
		id = &mine
	}

	sid, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}
	slots, err := s.repo.TeacherSlots(ctx, tx, *id)
	if err != nil {
		return nil, err
	}

	branchID, err := httpx.ResolveWriteBranch(ctx, tx, actor, nil, "timetable.read")
	if err != nil {
		return nil, err
	}
	name := "Timetable"
	if len(slots) > 0 && slots[0].TeacherName != "" {
		name = slots[0].TeacherName
	}
	return s.buildGrid(ctx, tx, branchID, sid, name, slots)
}

// buildGrid pivots slots into periods × days.
//
// Assembled here rather than in each client because every client would otherwise
// reimplement the same pivot and they would disagree about what an empty cell
// means — a free period and a break look identical in a list of slots and are
// completely different on a wall chart.
func (s *Service) buildGrid(ctx context.Context, tx pgx.Tx, branchID, sessionID uuid.UUID,
	title string, slots []Slot) (*Grid, error) {

	days, err := s.repo.WorkingWeek(ctx, tx, branchID, sessionID)
	if err != nil {
		return nil, err
	}
	grid := &Grid{Title: title, Days: days}
	if len(days) == 0 {
		return grid, nil
	}

	// Rows come from the default schedule's periods. A school running different
	// shapes on different days gets the default's rows as the frame, and a lesson
	// in a period the frame does not contain still appears — see below.
	byDay := make(map[int]int, len(days))
	for i, d := range days {
		byDay[d.DayOfWeek] = i
	}

	var frame []Period
	for _, d := range days {
		p, err := s.repo.Periods(ctx, tx, d.ScheduleID)
		if err != nil {
			return nil, err
		}
		if len(p) > len(frame) {
			frame = p
		}
	}

	rowOf := make(map[uuid.UUID]int, len(frame))
	for i, p := range frame {
		rowOf[p.ID] = i
		grid.Rows = append(grid.Rows, GridRow{Period: p, Cells: make([]*Slot, len(days))})
	}

	for i := range slots {
		slot := slots[i]
		col, ok := byDay[slot.DayOfWeek]
		if !ok {
			continue // a lesson on a day the school no longer works
		}
		row, ok := rowOf[slot.PeriodID]
		if !ok {
			// A period from a different schedule than the frame — a Saturday-only
			// period, say. Appended rather than dropped: a lesson that exists must
			// be visible somewhere, or somebody will teach to an empty room.
			grid.Rows = append(grid.Rows, GridRow{
				Period: Period{
					ID: slot.PeriodID, Name: slot.PeriodName, Sequence: slot.Sequence,
					StartsAt: slot.StartsAt, EndsAt: slot.EndsAt, Kind: "teaching",
				},
				Cells: make([]*Slot, len(days)),
			})
			row = len(grid.Rows) - 1
			rowOf[slot.PeriodID] = row
		}
		grid.Rows[row].Cells[col] = &slots[i]
	}
	return grid, nil
}

func (s *Service) SetSlot(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req SlotRequest) (*Slot, error) {
	if err := s.assertSectionInScope(ctx, tx, actor, req.SectionID); err != nil {
		return nil, err
	}

	id, err := s.repo.UpsertSlot(ctx, tx, req, &actor.UserID)
	if err != nil {
		return nil, clashError(err)
	}
	slots, err := s.repo.SectionSlots(ctx, tx, req.SectionID)
	if err != nil {
		return nil, err
	}
	for i := range slots {
		if slots[i].ID == id {
			return &slots[i], nil
		}
	}
	return nil, httpx.ErrNotFound
}

func (s *Service) DeleteSlot(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID) error {
	err := s.repo.DeleteSlot(ctx, tx, id, httpx.BranchFilter(actor, "timetable.manage"))
	if errors.Is(err, ErrNotFound) {
		return httpx.ErrNotFound
	}
	return err
}

// clashError turns the database's refusals into answers a person can act on.
//
// The messages name the constraint's meaning rather than its name: "this teacher
// already has a lesson then" is actionable, "duplicate key value violates unique
// constraint timetable_teacher_clash" is not.
func clashError(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "timetable_teacher_clash"):
		return httpx.NewError(http.StatusConflict, "teacher_busy",
			"That teacher already has a lesson in this period")
	case strings.Contains(msg, "timetable_room_clash"):
		return httpx.NewError(http.StatusConflict, "room_busy",
			"That room is already in use in this period")
	case strings.Contains(msg, "timetable_section_clash"):
		return httpx.NewError(http.StatusConflict, "section_busy",
			"This section already has a lesson in this period")
	case strings.Contains(msg, "cannot hold a lesson"):
		return httpx.Invalid("Nothing can be scheduled into a break or assembly",
			map[string]string{"period_id": "not_teaching"})
	case strings.Contains(msg, "not a working day"):
		return httpx.Invalid("That weekday is not a working day for this branch",
			map[string]string{"day_of_week": "not_working"})
	case strings.Contains(msg, "different bell schedule"):
		return httpx.Invalid("That period belongs to a different bell schedule from the one this day runs",
			map[string]string{"period_id": "wrong_schedule"})
	case strings.Contains(msg, "unknown section"):
		return httpx.Invalid("Unknown section", map[string]string{"section_id": "not_found"})
	case strings.Contains(msg, "unknown period"):
		return httpx.Invalid("Unknown period", map[string]string{"period_id": "not_found"})
	case strings.Contains(msg, "foreign key"):
		return httpx.Invalid("Unknown subject or teacher", nil)
	}
	return err
}

// ─── load ────────────────────────────────────────────────────────────────────

// Load is the report a head of department argues about: who is carrying how many
// periods, and who has room for more.
func (s *Service) Load(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, branchID *uuid.UUID) ([]Load, error) {
	// Crosses every teacher, so it is not something an 'own' scope account reads.
	if err := httpx.DenyOwnScope(actor, "timetable.read"); err != nil {
		return nil, err
	}
	id, err := httpx.ResolveWriteBranch(ctx, tx, actor, branchID, "timetable.read")
	if err != nil {
		return nil, err
	}
	sid, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}
	assigned, names, weekSlots, err := s.repo.TeacherLoad(ctx, tx, id, sid)
	if err != nil {
		return nil, err
	}
	return SummariseLoad(assigned, names, weekSlots), nil
}

// ─── scope ───────────────────────────────────────────────────────────────────

// assertSectionVisible applies 'own' scope: a parent or student may read the
// timetable of a section their child is in, and no other.
func (s *Service) assertSectionVisible(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, sectionID uuid.UUID) error {
	if !httpx.IsOwnScope(actor, "timetable.read") {
		return nil
	}
	sid, err := activeSession(ctx, tx)
	if err != nil {
		return err
	}
	mine, err := s.repo.SectionsForUser(ctx, tx, actor.UserID, sid)
	if err != nil {
		return err
	}
	for _, id := range mine {
		if id == sectionID {
			return nil
		}
	}
	// 404 rather than 403: confirming the section exists would leak the school's
	// structure to somebody probing ids.
	return httpx.ErrNotFound
}

func (s *Service) assertSectionInScope(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, sectionID uuid.UUID) error {
	_, branchID, err := s.repo.SectionLabel(ctx, tx, sectionID)
	if errors.Is(err, ErrNotFound) {
		return httpx.Invalid("Unknown section", map[string]string{"section_id": "not_found"})
	}
	if err != nil {
		return err
	}
	if scoped := httpx.BranchFilter(actor, "timetable.manage"); scoped != nil && *scoped != branchID {
		return httpx.ErrNotFound
	}
	return nil
}
