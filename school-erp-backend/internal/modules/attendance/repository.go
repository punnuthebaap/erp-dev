package attendance

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var (
	ErrNotFound    = errors.New("not found")
	ErrNoEnrolment = errors.New("no enrolment for this user")
)

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

// severityOrder reduces a day with several period marks to one status: the worst
// one recorded. Without this, a student absent for two periods and present for
// six counts in both buckets and the percentages exceed 100.
//
// The parentheses around the array constructor are required: Postgres will not
// subscript an ARRAY[...] literal directly, and omitting them is a bare
// "syntax error at or near [" that says nothing about which expression it means.
const severityOrder = `(ARRAY['absent','half_day','late','leave','excused','present'])`

const dayRollup = `
	SELECT a.enrollment_id, a.attendance_date,
	       ` + severityOrder + `[min(array_position(` + severityOrder + `, a.status))] AS status,
	       min(a.remarks) AS remarks
	  FROM student_attendance a`

// ─── lookups the service authorises against ──────────────────────────────────

func (r *Repository) SectionInfo(ctx context.Context, tx pgx.Tx, sectionID uuid.UUID) (*sectionInfo, error) {
	var si sectionInfo
	err := tx.QueryRow(ctx, `
		SELECT sec.id, c.id, c.branch_id, c.session_id, c.name, sec.name
		  FROM sections sec
		  JOIN classes c ON c.id = sec.class_id
		 WHERE sec.id = $1`, sectionID,
	).Scan(&si.SectionID, &si.ClassID, &si.BranchID, &si.SessionID, &si.ClassName, &si.SectionName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &si, err
}

// StaffIDForUser maps a login back to its employee record. Teachers are granted
// attendance at 'own' scope, and "own" for a teacher means "the sections I
// actually teach" — which is a fact about staff, not about the JWT.
func (r *Repository) StaffIDForUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM staff WHERE user_id = $1 AND status <> 'left'`, userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return id, err
}

// TeachesSection is the whole of the teacher 'own' scope: class teacher of the
// section, or assigned a subject in it. A class_subjects row with a NULL
// section_id applies to every section of the class.
func (r *Repository) TeachesSection(ctx context.Context, tx pgx.Tx, staffID, sectionID uuid.UUID) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM sections s
			 WHERE s.id = $2 AND s.class_teacher_id = $1
			UNION ALL
			SELECT 1 FROM class_subjects cs
			  JOIN sections s ON s.class_id = cs.class_id
			 WHERE s.id = $2 AND cs.teacher_id = $1
			   AND (cs.section_id IS NULL OR cs.section_id = $2)
		)`, staffID, sectionID).Scan(&ok)
	return ok, err
}

// EnrolmentsForUser resolves the 'own' scope for students and parents: the
// signed-in student's own enrolment, or every child of the signed-in guardian.
func (r *Repository) EnrolmentsForUser(ctx context.Context, tx pgx.Tx, sessionID, userID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `
		SELECT en.id
		  FROM student_enrollments en
		  JOIN students s ON s.id = en.student_id
		 WHERE en.session_id = $1
		   AND (s.user_id = $2 OR EXISTS (
		        SELECT 1 FROM guardians g WHERE g.student_id = s.id AND g.user_id = $2))`,
		sessionID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (r *Repository) EnrolmentStudent(ctx context.Context, tx pgx.Tx, studentID, sessionID uuid.UUID) (uuid.UUID, uuid.UUID, error) {
	var enID, branchID uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT en.id, s.branch_id
		  FROM student_enrollments en
		  JOIN students s ON s.id = en.student_id
		 WHERE en.student_id = $1 AND en.session_id = $2`, studentID, sessionID).Scan(&enID, &branchID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, uuid.Nil, ErrNoEnrolment
	}
	return enID, branchID, err
}

// ─── settings and calendar ───────────────────────────────────────────────────

func (r *Repository) Settings(ctx context.Context, tx pgx.Tx, branchID uuid.UUID) (*Settings, error) {
	var s Settings
	err := tx.QueryRow(ctx, `
		SELECT branch_id, weekly_offs, mode, periods_per_day, notify_absent, notify_after::text
		  FROM attendance_settings WHERE branch_id = $1`, branchID,
	).Scan(&s.BranchID, &s.WeeklyOffs, &s.Mode, &s.PeriodsPerDay, &s.NotifyAbsent, &s.NotifyAfter)
	if errors.Is(err, pgx.ErrNoRows) {
		// A branch created before this migration, or by a code path that skipped
		// the seed. Defaults rather than an error: attendance must never be
		// blocked by a settings row nobody knew they needed.
		return &Settings{BranchID: branchID, WeeklyOffs: []int16{0}, Mode: "daily", PeriodsPerDay: 8,
			NotifyAbsent: true, NotifyAfter: "10:30:00"}, nil
	}
	return &s, err
}

// ClosedReason returns why a date is not a working day, or nil if it is one.
func (r *Repository) ClosedReason(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, date string, weeklyOffs []int16) (*string, error) {
	var name *string
	err := tx.QueryRow(ctx, `
		SELECT CASE
		  WHEN h.id IS NOT NULL AND NOT h.is_working THEN h.name
		  WHEN h.id IS NOT NULL THEN NULL
		  WHEN EXTRACT(dow FROM $2::date)::smallint = ANY($3::smallint[]) THEN 'Weekly off'
		  ELSE NULL
		END
		FROM (SELECT 1) x
		LEFT JOIN holidays h ON h.branch_id = $1 AND h.date = $2::date`,
		branchID, date, int16ArrayLiteral(weeklyOffs)).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return name, err
}

// WorkingDays counts the days a school actually ran, which is the denominator of
// every attendance percentage the product will ever show a parent.
func (r *Repository) WorkingDays(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, from, to string, weeklyOffs []int16) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `
		SELECT count(*)
		  FROM generate_series($2::date, $3::date, interval '1 day') AS d
		 WHERE NOT (EXTRACT(dow FROM d)::smallint = ANY($4::smallint[]))
		   AND NOT EXISTS (
		       SELECT 1 FROM holidays h
		        WHERE h.branch_id = $1 AND h.date = d::date AND NOT h.is_working)`,
		branchID, from, to, int16ArrayLiteral(weeklyOffs)).Scan(&n)
	return n, err
}

func (r *Repository) ListHolidays(ctx context.Context, tx pgx.Tx, sessionID uuid.UUID, branchID *uuid.UUID) ([]Holiday, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, branch_id, date::text, name, type, is_working
		  FROM holidays
		 WHERE session_id = $1 AND ($2::uuid IS NULL OR branch_id = $2)
		 ORDER BY date`, sessionID, branchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Holiday{}
	for rows.Next() {
		var h Holiday
		if err := rows.Scan(&h.ID, &h.BranchID, &h.Date, &h.Name, &h.Type, &h.IsWorking); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (r *Repository) UpsertHoliday(ctx context.Context, tx pgx.Tx, branchID, sessionID uuid.UUID, req HolidayRequest) (*Holiday, error) {
	typ := req.Type
	if typ == "" {
		typ = "holiday"
	}
	var h Holiday
	err := tx.QueryRow(ctx, `
		INSERT INTO holidays (branch_id, session_id, date, name, type, is_working)
		VALUES ($1, $2, $3::date, $4, $5, $6)
		ON CONFLICT (branch_id, date) DO UPDATE
		   SET name = EXCLUDED.name, type = EXCLUDED.type, is_working = EXCLUDED.is_working
		RETURNING id, branch_id, date::text, name, type, is_working`,
		branchID, sessionID, req.Date, req.Name, typ, req.IsWorking,
	).Scan(&h.ID, &h.BranchID, &h.Date, &h.Name, &h.Type, &h.IsWorking)
	return &h, err
}

func (r *Repository) DeleteHoliday(ctx context.Context, tx pgx.Tx, id uuid.UUID, branchID *uuid.UUID) error {
	tag, err := tx.Exec(ctx, `
		DELETE FROM holidays WHERE id = $1 AND ($2::uuid IS NULL OR branch_id = $2)`, id, branchID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ─── the register ────────────────────────────────────────────────────────────

func (r *Repository) Roster(ctx context.Context, tx pgx.Tx, sectionID uuid.UUID, date string, period int16) ([]RosterEntry, error) {
	rows, err := tx.Query(ctx, `
		SELECT en.id, s.id, s.admission_no,
		       s.first_name || COALESCE(' ' || s.last_name, ''),
		       en.roll_no, s.photo_key, a.status, a.remarks, a.marked_at
		  FROM student_enrollments en
		  JOIN students s ON s.id = en.student_id
		  LEFT JOIN student_attendance a
		         ON a.enrollment_id = en.id
		        AND a.attendance_date = $2::date
		        AND a.period = $3::smallint
		 WHERE en.section_id = $1 AND en.status = 'enrolled' AND s.status = 'active'
		 ORDER BY `+rollNoOrder+`, s.first_name`, sectionID, date, period)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []RosterEntry{}
	for rows.Next() {
		var e RosterEntry
		if err := rows.Scan(&e.EnrollmentID, &e.StudentID, &e.AdmissionNo, &e.Name,
			&e.RollNo, &e.PhotoKey, &e.Status, &e.Remarks, &e.MarkedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Roll numbers are text ('12', '12A', 'R-3'), so sort by the digits when there
// are any and fall back to the string. A register out of roll order is the first
// thing a teacher complains about.
const rollNoOrder = `
	COALESCE(NULLIF(regexp_replace(COALESCE(en.roll_no, ''), '\D', '', 'g'), '')::int, 2147483647),
	en.roll_no`

// Mark upserts a batch. section_id is derived from the enrolment rather than
// taken from the request, and the join drops any enrolment that is not in this
// section — so a stale roster on a teacher's phone cannot write into a section
// they were never authorised for.
func (r *Repository) Mark(ctx context.Context, tx pgx.Tx, sectionID uuid.UUID, date string, period int16,
	subjectID *uuid.UUID, source string, markedBy uuid.UUID, entries []MarkEntry) (int, error) {

	// []string, not []uuid.UUID. Under QueryExecModeExec pgx has no statement
	// description to infer parameter OIDs from and cannot encode a []uuid.UUID —
	// it fails client-side, before the query is sent. Same reason the imports and
	// academics repositories do this.
	ids := make([]string, 0, len(entries))
	statuses := make([]string, 0, len(entries))
	remarks := make([]string, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, e.EnrollmentID.String())
		statuses = append(statuses, e.Status)
		remarks = append(remarks, e.Remarks)
	}

	var subj any
	if subjectID != nil {
		subj = subjectID.String()
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO student_attendance
		    (attendance_date, enrollment_id, period, section_id, status, subject_id, remarks, source, marked_by)
		SELECT $1::date, en.id, $2::smallint, en.section_id, m.status, $3::uuid,
		       NULLIF(m.remarks, ''), $4, $5::uuid
		  FROM unnest($6::uuid[], $7::text[], $8::text[]) AS m(enrollment_id, status, remarks)
		  JOIN student_enrollments en
		    ON en.id = m.enrollment_id AND en.section_id = $9::uuid AND en.status = 'enrolled'
		ON CONFLICT (attendance_date, enrollment_id, period) DO UPDATE
		   SET status    = EXCLUDED.status,
		       remarks   = EXCLUDED.remarks,
		       subject_id = EXCLUDED.subject_id,
		       source    = EXCLUDED.source,
		       marked_by = EXCLUDED.marked_by,
		       marked_at = now()`,
		date, period, subj, source, markedBy.String(), ids, statuses, remarks, sectionID.String())
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (r *Repository) CountAbsent(ctx context.Context, tx pgx.Tx, sectionID uuid.UUID, date string, period int16) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `
		SELECT count(*) FROM student_attendance
		 WHERE section_id = $1 AND attendance_date = $2::date AND period = $3::smallint
		   AND status IN ('absent', 'half_day')`, sectionID, date, period).Scan(&n)
	return n, err
}

// ─── reporting ───────────────────────────────────────────────────────────────

func (r *Repository) SectionSummary(ctx context.Context, tx pgx.Tx, sectionID uuid.UUID, from, to string) ([]StudentSummary, error) {
	rows, err := tx.Query(ctx, `
		WITH roster AS (
			SELECT en.id AS enrollment_id, s.id AS student_id, en.roll_no,
			       s.first_name || COALESCE(' ' || s.last_name, '') AS name
			  FROM student_enrollments en
			  JOIN students s ON s.id = en.student_id
			 WHERE en.section_id = $1 AND en.status = 'enrolled'
		),
		day AS (`+dayRollup+`
			  JOIN roster r ON r.enrollment_id = a.enrollment_id
			 WHERE a.attendance_date BETWEEN $2::date AND $3::date
			 GROUP BY a.enrollment_id, a.attendance_date
		)
		SELECT r.student_id, r.name, r.roll_no,
		       count(d.*) FILTER (WHERE d.status IN ('present', 'late', 'excused')),
		       count(d.*) FILTER (WHERE d.status = 'absent'),
		       count(d.*) FILTER (WHERE d.status = 'late'),
		       count(d.*) FILTER (WHERE d.status IN ('leave', 'half_day'))
		  FROM roster r
		  LEFT JOIN day d ON d.enrollment_id = r.enrollment_id
		 GROUP BY r.student_id, r.name, r.roll_no
		 ORDER BY COALESCE(NULLIF(regexp_replace(COALESCE(r.roll_no, ''), '\D', '', 'g'), '')::int, 2147483647),
		          r.name`, sectionID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []StudentSummary{}
	for rows.Next() {
		var s StudentSummary
		if err := rows.Scan(&s.StudentID, &s.Name, &s.RollNo,
			&s.Present, &s.Absent, &s.Late, &s.Leave); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *Repository) StudentDays(ctx context.Context, tx pgx.Tx, enrolmentID uuid.UUID, from, to string) ([]DayMark, error) {
	rows, err := tx.Query(ctx, `
		SELECT a.attendance_date::text, a.period, a.status, sub.name, a.remarks
		  FROM student_attendance a
		  LEFT JOIN subjects sub ON sub.id = a.subject_id
		 WHERE a.enrollment_id = $1 AND a.attendance_date BETWEEN $2::date AND $3::date
		 ORDER BY a.attendance_date, a.period`, enrolmentID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DayMark{}
	for rows.Next() {
		var d DayMark
		if err := rows.Scan(&d.Date, &d.Period, &d.Status, &d.Subject, &d.Remarks); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *Repository) StudentTotals(ctx context.Context, tx pgx.Tx, enrolmentID uuid.UUID, from, to string) (present, absent, late, leave int, err error) {
	err = tx.QueryRow(ctx, `
		WITH day AS (`+dayRollup+`
			 WHERE a.enrollment_id = $1 AND a.attendance_date BETWEEN $2::date AND $3::date
			 GROUP BY a.enrollment_id, a.attendance_date
		)
		SELECT count(*) FILTER (WHERE status IN ('present', 'late', 'excused')),
		       count(*) FILTER (WHERE status = 'absent'),
		       count(*) FILTER (WHERE status = 'late'),
		       count(*) FILTER (WHERE status IN ('leave', 'half_day'))
		  FROM day`, enrolmentID, from, to).Scan(&present, &absent, &late, &leave)
	return
}

func (r *Repository) StudentName(ctx context.Context, tx pgx.Tx, studentID uuid.UUID) (string, error) {
	var n string
	err := tx.QueryRow(ctx, `
		SELECT first_name || COALESCE(' ' || last_name, '') FROM students WHERE id = $1`, studentID).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return n, err
}

// AbsentGuardians feeds the absence-alert job: every student marked absent on a
// date, with the phone the school should actually call. Primary guardian first,
// falling back to any guardian with a number, then to the student's own phone.
func (r *Repository) AbsentGuardians(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, date string) ([]AbsenceContact, error) {
	rows, err := tx.Query(ctx, `
		WITH day AS (`+dayRollup+`
			  JOIN student_enrollments en ON en.id = a.enrollment_id
			  JOIN students s ON s.id = en.student_id
			 WHERE a.attendance_date = $2::date AND s.branch_id = $1
			 GROUP BY a.enrollment_id, a.attendance_date
		)
		SELECT s.id, s.first_name || COALESCE(' ' || s.last_name, ''),
		       c.name || ' ' || sec.name,
		       COALESCE(g.name, ''), COALESCE(g.phone, s.phone, ''), d.status,
		       COALESCE(g.user_id, s.user_id)
		  FROM day d
		  JOIN student_enrollments en ON en.id = d.enrollment_id
		  JOIN students s   ON s.id = en.student_id
		  JOIN sections sec ON sec.id = en.section_id
		  JOIN classes c    ON c.id = sec.class_id
		  LEFT JOIN LATERAL (
		      SELECT g.name, g.phone, g.user_id FROM guardians g
		       WHERE g.student_id = s.id AND (g.phone IS NOT NULL OR g.user_id IS NOT NULL)
		       ORDER BY g.is_primary DESC, (g.user_id IS NOT NULL) DESC
		       LIMIT 1
		  ) g ON true
		 WHERE d.status IN ('absent', 'half_day')`, branchID, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []AbsenceContact{}
	for rows.Next() {
		var a AbsenceContact
		if err := rows.Scan(&a.StudentID, &a.StudentName, &a.ClassSection,
			&a.GuardianName, &a.Phone, &a.Status, &a.UserID); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AbsenceContact is what the notification worker needs and nothing more.
//
// UserID matters as much as Phone: without it the in_app channel can never fire,
// so an alert to a guardian who uses the app but whose number is missing would be
// recorded as unreachable while they are looking straight at their inbox.
type AbsenceContact struct {
	StudentID    uuid.UUID
	StudentName  string
	ClassSection string
	GuardianName string
	Phone        string
	Status       string
	UserID       *uuid.UUID
}

// ─── staff attendance ────────────────────────────────────────────────────────

func (r *Repository) StaffRoster(ctx context.Context, tx pgx.Tx, branchID *uuid.UUID, date string) ([]StaffEntry, error) {
	rows, err := tx.Query(ctx, `
		SELECT st.id, st.employee_code,
		       st.first_name || COALESCE(' ' || st.last_name, ''),
		       d.name, sa.status, sa.check_in::text, sa.check_out::text, sa.remarks
		  FROM staff st
		  LEFT JOIN designations d ON d.id = st.designation_id
		  LEFT JOIN staff_attendance sa
		         ON sa.staff_id = st.id AND sa.attendance_date = $2::date
		 WHERE st.status <> 'left' AND ($1::uuid IS NULL OR st.branch_id = $1)
		 ORDER BY st.employee_code`, branchID, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []StaffEntry{}
	for rows.Next() {
		var e StaffEntry
		if err := rows.Scan(&e.StaffID, &e.EmployeeCode, &e.Name, &e.Designation,
			&e.Status, &e.CheckIn, &e.CheckOut, &e.Remarks); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (r *Repository) MarkStaff(ctx context.Context, tx pgx.Tx, branchID *uuid.UUID, date string,
	markedBy uuid.UUID, entries []StaffMarkEntry) (int, error) {

	ids := make([]string, 0, len(entries))
	statuses := make([]string, 0, len(entries))
	checkIn := make([]string, 0, len(entries))
	checkOut := make([]string, 0, len(entries))
	remarks := make([]string, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, e.StaffID.String())
		statuses = append(statuses, e.Status)
		checkIn = append(checkIn, e.CheckIn)
		checkOut = append(checkOut, e.CheckOut)
		remarks = append(remarks, e.Remarks)
	}

	// worked_minutes is derived here rather than read back later, so a corrected
	// check_out cannot silently change a payroll month that was already signed off.
	tag, err := tx.Exec(ctx, `
		INSERT INTO staff_attendance
		    (staff_id, branch_id, attendance_date, status, check_in, check_out, worked_minutes, remarks, source, marked_by)
		SELECT st.id, st.branch_id, $1::date, m.status,
		       NULLIF(m.check_in, '')::time, NULLIF(m.check_out, '')::time,
		       CASE WHEN NULLIF(m.check_in, '') IS NOT NULL AND NULLIF(m.check_out, '') IS NOT NULL
		            THEN EXTRACT(epoch FROM (m.check_out::time - m.check_in::time))::int / 60
		       END,
		       NULLIF(m.remarks, ''), 'web', $2::uuid
		  FROM unnest($3::uuid[], $4::text[], $5::text[], $6::text[], $7::text[])
		       AS m(staff_id, status, check_in, check_out, remarks)
		  JOIN staff st ON st.id = m.staff_id AND ($8::uuid IS NULL OR st.branch_id = $8)
		ON CONFLICT (staff_id, attendance_date) DO UPDATE
		   SET status = EXCLUDED.status,
		       check_in = EXCLUDED.check_in,
		       check_out = EXCLUDED.check_out,
		       worked_minutes = EXCLUDED.worked_minutes,
		       remarks = EXCLUDED.remarks,
		       marked_by = EXCLUDED.marked_by,
		       marked_at = now()`,
		date, markedBy.String(), ids, statuses, checkIn, checkOut, remarks, branchIDArg(branchID))
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// EnsurePartitions creates the coming months' partitions for this school. Called
// by the monthly maintenance job; safe to run any number of times.
func (r *Repository) EnsurePartitions(ctx context.Context, tx pgx.Tx, months int) error {
	_, err := tx.Exec(ctx, `SELECT ensure_monthly_partitions('student_attendance', $1::int)`, months)
	return err
}

// ─── helpers ─────────────────────────────────────────────────────────────────

// int16ArrayLiteral renders {0,6}. Passed as a plain string and cast in SQL:
// under QueryExecModeExec pgx has no type description to infer an int2[] OID
// from, exactly as with uuid arrays.
func int16ArrayLiteral(v []int16) string {
	if len(v) == 0 {
		return "{}"
	}
	parts := make([]string, 0, len(v))
	for _, n := range v {
		parts = append(parts, strconv.Itoa(int(n)))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// branchIDArg keeps the nil-means-school-wide convention working through the
// $n::uuid IS NULL idiom without a *string dance at every call site.
func branchIDArg(b *uuid.UUID) any {
	if b == nil {
		return nil
	}
	return b.String()
}
