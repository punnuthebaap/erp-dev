package attendance

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/httpx"
)

var (
	errNoSession = httpx.NewError(http.StatusConflict, "no_active_session",
		"No academic session is active. Create one before taking attendance.")
	errNotYourSection = httpx.NewError(http.StatusForbidden, "not_your_section",
		"You can only take attendance for sections you teach")
	errNoStaffRecord = httpx.NewError(http.StatusForbidden, "no_staff_record",
		"Your login is not linked to a staff record, so section access cannot be determined")
)

type Service struct{ repo *Repository }

func NewService(r *Repository) *Service { return &Service{repo: r} }

func activeSession(ctx context.Context, tx pgx.Tx) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM academic_sessions WHERE is_active`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, errNoSession
	}
	return id, err
}

// authoriseSection is the gate every register read and write passes through.
//
// Three scopes, three different questions:
//
//	school → nothing to check
//	branch → is this section on my campus?
//	own    → do I actually teach it?
//
// The 'own' branch is the one that matters. A teacher's JWT says nothing about
// which sections they teach, so this resolves their staff record and asks the
// timetable. Skipping it would make attendance.mark effectively branch-wide for
// every teacher in the school.
func (s *Service) authoriseSection(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, perm string, sectionID uuid.UUID) (*sectionInfo, error) {
	si, err := s.repo.SectionInfo(ctx, tx, sectionID)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	if scoped := httpx.BranchFilter(actor, perm); scoped != nil && *scoped != si.BranchID {
		// 404 rather than 403: a 403 would confirm the section exists elsewhere
		// in the school, which is the same reasoning the staff module uses.
		return nil, httpx.ErrNotFound
	}

	if httpx.IsOwnScope(actor, perm) {
		staffID, err := s.repo.StaffIDForUser(ctx, tx, actor.UserID)
		if errors.Is(err, ErrNotFound) {
			return nil, errNoStaffRecord
		}
		if err != nil {
			return nil, err
		}
		teaches, err := s.repo.TeachesSection(ctx, tx, staffID, sectionID)
		if err != nil {
			return nil, err
		}
		if !teaches {
			return nil, errNotYourSection
		}
	}
	return si, nil
}

// ─── register ────────────────────────────────────────────────────────────────

func (s *Service) Roster(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, sectionID uuid.UUID, date string, period int16) (*Roster, error) {
	if date == "" {
		date = time.Now().Format("2006-01-02")
	}
	if err := validDate(date); err != nil {
		return nil, err
	}

	si, err := s.authoriseSection(ctx, tx, actor, "attendance.read", sectionID)
	if err != nil {
		return nil, err
	}

	settings, err := s.repo.Settings(ctx, tx, si.BranchID)
	if err != nil {
		return nil, err
	}
	if settings.Mode == "daily" {
		// Ignore whatever the client sent. A daily-mode school writing period 3
		// would create a register nothing else reads.
		period = PeriodWholeDay
	}

	closed, err := s.repo.ClosedReason(ctx, tx, si.BranchID, date, settings.WeeklyOffs)
	if err != nil {
		return nil, err
	}

	students, err := s.repo.Roster(ctx, tx, sectionID, date, period)
	if err != nil {
		return nil, err
	}

	marked := 0
	for _, e := range students {
		if e.Status != nil {
			marked++
		}
	}

	return &Roster{
		Date: date, SectionID: sectionID, ClassName: si.ClassName, SectionName: si.SectionName,
		Period: period, Mode: settings.Mode,
		IsClosed: closed != nil, ClosedFor: closed,
		Total: len(students), Marked: marked, Students: students,
	}, nil
}

func (s *Service) Mark(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req MarkRequest) (*MarkResult, error) {
	if err := validDate(req.Date); err != nil {
		return nil, err
	}
	// Attendance is a claim about the past and the present, never the future.
	if req.Date > time.Now().Format("2006-01-02") {
		return nil, httpx.Invalid("Attendance cannot be taken for a future date",
			map[string]string{"date": "future"})
	}
	if len(req.Entries) > 500 {
		return nil, httpx.Invalid("Too many entries in one request; mark one section at a time", nil)
	}

	si, err := s.authoriseSection(ctx, tx, actor, "attendance.mark", req.SectionID)
	if err != nil {
		return nil, err
	}

	settings, err := s.repo.Settings(ctx, tx, si.BranchID)
	if err != nil {
		return nil, err
	}
	period := req.Period
	if settings.Mode == "daily" {
		period = PeriodWholeDay
	} else if period < 1 || period > settings.PeriodsPerDay {
		return nil, httpx.Invalid("Period is outside this school's timetable",
			map[string]string{"period": "out_of_range"})
	}

	source := req.Source
	if source == "" {
		source = "web"
	}

	n, err := s.repo.Mark(ctx, tx, req.SectionID, req.Date, period, req.SubjectID, source, actor.UserID, req.Entries)
	if err != nil {
		if strings.Contains(err.Error(), "no partition of relation") {
			// The monthly job has not run far enough ahead, or someone is
			// backfilling an old year. Say so rather than returning a 500.
			return nil, httpx.NewError(http.StatusConflict, "date_out_of_range",
				"Attendance storage is not prepared for that date. Ask an administrator to run partition maintenance.")
		}
		return nil, err
	}

	absent, err := s.repo.CountAbsent(ctx, tx, req.SectionID, req.Date, period)
	if err != nil {
		return nil, err
	}

	return &MarkResult{
		Date: req.Date, Period: period, Marked: n, Absent: absent,
		Skipped: len(req.Entries) - n,
	}, nil
}

// ─── reports ─────────────────────────────────────────────────────────────────

func (s *Service) SectionSummary(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, sectionID uuid.UUID, from, to string) (map[string]any, error) {
	from, to, err := normaliseRange(from, to)
	if err != nil {
		return nil, err
	}

	// A user with attendance.report reads any section they can see; otherwise the
	// stricter attendance.read gate applies, which for a teacher means their own.
	perm := "attendance.read"
	if _, ok := actor.Can("attendance.report"); ok {
		perm = "attendance.report"
	}
	si, err := s.authoriseSection(ctx, tx, actor, perm, sectionID)
	if err != nil {
		return nil, err
	}

	settings, err := s.repo.Settings(ctx, tx, si.BranchID)
	if err != nil {
		return nil, err
	}
	working, err := s.repo.WorkingDays(ctx, tx, si.BranchID, from, to, settings.WeeklyOffs)
	if err != nil {
		return nil, err
	}

	rows, err := s.repo.SectionSummary(ctx, tx, sectionID, from, to)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].Working = working
		rows[i].Percentage = percentage(rows[i].Present, working)
	}

	return map[string]any{
		"section_id": sectionID, "class_name": si.ClassName, "section_name": si.SectionName,
		"from": from, "to": to, "working_days": working, "students": rows,
	}, nil
}

// Student returns one child's attendance. This is the parent app's main screen,
// so the 'own' scope check here is the one that keeps a parent out of another
// family's record.
func (s *Service) Student(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, studentID uuid.UUID, from, to string) (*StudentAttendance, error) {
	from, to, err := normaliseRange(from, to)
	if err != nil {
		return nil, err
	}
	sessionID, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}

	enrolmentID, branchID, err := s.repo.EnrolmentStudent(ctx, tx, studentID, sessionID)
	if errors.Is(err, ErrNoEnrolment) {
		return nil, httpx.NewError(http.StatusConflict, "not_enrolled",
			"This student has no enrolment in the active session")
	}
	if err != nil {
		return nil, err
	}

	if scoped := httpx.BranchFilter(actor, "attendance.read"); scoped != nil && *scoped != branchID {
		return nil, httpx.ErrNotFound
	}
	if httpx.IsOwnScope(actor, "attendance.read") {
		mine, err := s.repo.EnrolmentsForUser(ctx, tx, sessionID, actor.UserID)
		if err != nil {
			return nil, err
		}
		if !contains(mine, enrolmentID) {
			// A teacher reaching a student in a section they teach is legitimate;
			// fall back to the timetable check before refusing.
			if err := s.teacherOwnsStudent(ctx, tx, actor, enrolmentID); err != nil {
				return nil, err
			}
		}
	}

	name, err := s.repo.StudentName(ctx, tx, studentID)
	if err != nil {
		return nil, err
	}
	days, err := s.repo.StudentDays(ctx, tx, enrolmentID, from, to)
	if err != nil {
		return nil, err
	}
	present, absent, late, leave, err := s.repo.StudentTotals(ctx, tx, enrolmentID, from, to)
	if err != nil {
		return nil, err
	}
	settings, err := s.repo.Settings(ctx, tx, branchID)
	if err != nil {
		return nil, err
	}
	working, err := s.repo.WorkingDays(ctx, tx, branchID, from, to, settings.WeeklyOffs)
	if err != nil {
		return nil, err
	}

	return &StudentAttendance{
		StudentID: studentID, Name: name, From: from, To: to,
		Present: present, Absent: absent, Late: late, Leave: leave,
		Working: working, Percentage: percentage(present, working), Days: days,
	}, nil
}

func (s *Service) teacherOwnsStudent(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, enrolmentID uuid.UUID) error {
	staffID, err := s.repo.StaffIDForUser(ctx, tx, actor.UserID)
	if err != nil {
		// Not a teacher and not their own child: nothing left to check.
		return httpx.ErrNotFound
	}
	var sectionID uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT section_id FROM student_enrollments WHERE id = $1`, enrolmentID).Scan(&sectionID); err != nil {
		return httpx.ErrNotFound
	}
	teaches, err := s.repo.TeachesSection(ctx, tx, staffID, sectionID)
	if err != nil {
		return err
	}
	if !teaches {
		return httpx.ErrNotFound
	}
	return nil
}

// ─── calendar ────────────────────────────────────────────────────────────────

func (s *Service) Settings(ctx context.Context, tx pgx.Tx, actor *httpx.Actor) (*Settings, error) {
	branchID := httpx.BranchFilter(actor, "calendar.read")
	if branchID == nil {
		// School-wide users still need a concrete branch's calendar; use the
		// primary one rather than inventing a school-level default.
		var id uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT id FROM branches ORDER BY created_at LIMIT 1`).Scan(&id); err != nil {
			return nil, err
		}
		branchID = &id
	}
	return s.repo.Settings(ctx, tx, *branchID)
}

func (s *Service) Holidays(ctx context.Context, tx pgx.Tx, actor *httpx.Actor) ([]Holiday, error) {
	sessionID, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}
	return s.repo.ListHolidays(ctx, tx, sessionID, httpx.BranchFilter(actor, "calendar.read"))
}

func (s *Service) CreateHoliday(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req HolidayRequest) (*Holiday, error) {
	if err := validDate(req.Date); err != nil {
		return nil, err
	}
	sessionID, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}

	branchID := uuid.Nil
	if scoped := httpx.BranchFilter(actor, "calendar.manage"); scoped != nil {
		branchID = *scoped
	} else if req.BranchID != nil {
		branchID = *req.BranchID
	} else {
		return nil, httpx.Invalid("branch_id is required for school-wide users",
			map[string]string{"branch_id": "required"})
	}
	return s.repo.UpsertHoliday(ctx, tx, branchID, sessionID, req)
}

func (s *Service) DeleteHoliday(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID) error {
	err := s.repo.DeleteHoliday(ctx, tx, id, httpx.BranchFilter(actor, "calendar.manage"))
	if errors.Is(err, ErrNotFound) {
		return httpx.ErrNotFound
	}
	return err
}

// ─── staff ───────────────────────────────────────────────────────────────────

func (s *Service) StaffRoster(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, date string) (map[string]any, error) {
	if date == "" {
		date = time.Now().Format("2006-01-02")
	}
	if err := validDate(date); err != nil {
		return nil, err
	}
	rows, err := s.repo.StaffRoster(ctx, tx, httpx.BranchFilter(actor, "staff_attendance.read"), date)
	if err != nil {
		return nil, err
	}
	marked := 0
	for _, e := range rows {
		if e.Status != nil {
			marked++
		}
	}
	return map[string]any{"date": date, "total": len(rows), "marked": marked, "staff": rows}, nil
}

func (s *Service) MarkStaff(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req StaffMarkRequest) (map[string]any, error) {
	if err := validDate(req.Date); err != nil {
		return nil, err
	}
	if req.Date > time.Now().Format("2006-01-02") {
		return nil, httpx.Invalid("Attendance cannot be taken for a future date",
			map[string]string{"date": "future"})
	}

	n, err := s.repo.MarkStaff(ctx, tx, httpx.BranchFilter(actor, "staff_attendance.mark"),
		req.Date, actor.UserID, req.Entries)
	if err != nil {
		if strings.Contains(err.Error(), "invalid input syntax for type time") {
			return nil, httpx.Invalid("Check-in and check-out must be HH:MM", nil)
		}
		return nil, err
	}
	return map[string]any{"date": req.Date, "marked": n, "skipped": len(req.Entries) - n}, nil
}

// ─── helpers ─────────────────────────────────────────────────────────────────

func validDate(d string) error {
	if _, err := time.Parse("2006-01-02", d); err != nil {
		return httpx.Invalid("Dates must be YYYY-MM-DD", map[string]string{"date": "format"})
	}
	return nil
}

// normaliseRange defaults to the current month and caps the span. An unbounded
// range against a partitioned 9M-row table scans every partition.
func normaliseRange(from, to string) (string, string, error) {
	now := time.Now()
	if from == "" {
		from = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02")
	}
	if to == "" {
		to = now.Format("2006-01-02")
	}
	f, err := time.Parse("2006-01-02", from)
	if err != nil {
		return "", "", httpx.Invalid("from must be YYYY-MM-DD", map[string]string{"from": "format"})
	}
	t, err := time.Parse("2006-01-02", to)
	if err != nil {
		return "", "", httpx.Invalid("to must be YYYY-MM-DD", map[string]string{"to": "format"})
	}
	if t.Before(f) {
		return "", "", httpx.Invalid("to must not be before from", map[string]string{"to": "range"})
	}
	if t.Sub(f) > 400*24*time.Hour {
		return "", "", httpx.Invalid("Range cannot exceed one academic year", map[string]string{"to": "range"})
	}
	return from, to, nil
}

func percentage(present, working int) float64 {
	if working <= 0 {
		return 0
	}
	p := float64(present) / float64(working) * 100
	// One decimal place; a report card showing 87.34782608695652% is nobody's idea
	// of an improvement.
	return float64(int(p*10+0.5)) / 10
}

func contains(ids []uuid.UUID, id uuid.UUID) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}
