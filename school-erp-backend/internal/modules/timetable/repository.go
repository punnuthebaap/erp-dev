package timetable

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrNotFound = errors.New("not found")

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

// Times cross this boundary as text in HH:MM form. Postgres renders a `time` as
// HH:MM:SS; trimming to the minute here means every client shows the same thing
// without each one deciding how to format seconds nobody set.

// ─── schedules ───────────────────────────────────────────────────────────────

func (r *Repository) ListSchedules(ctx context.Context, tx pgx.Tx, branchID *uuid.UUID, sessionID uuid.UUID) ([]Schedule, error) {
	rows, err := tx.Query(ctx, `
		SELECT s.id, s.branch_id, s.session_id, s.name, s.is_default, s.created_at,
		       COALESCE(array_agg(w.day_of_week ORDER BY w.day_of_week)
		                FILTER (WHERE w.day_of_week IS NOT NULL), '{}')
		  FROM bell_schedules s
		  LEFT JOIN working_days w ON w.schedule_id = s.id
		 WHERE s.session_id = $1 AND ($2::uuid IS NULL OR s.branch_id = $2)
		 GROUP BY s.id
		 ORDER BY s.is_default DESC, s.name`, sessionID, branchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Schedule
	for rows.Next() {
		var s Schedule
		if err := rows.Scan(&s.ID, &s.BranchID, &s.SessionID, &s.Name, &s.IsDefault,
			&s.CreatedAt, &s.Days); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Periods, err = r.Periods(ctx, tx, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r *Repository) Periods(ctx context.Context, tx pgx.Tx, scheduleID uuid.UUID) ([]Period, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, schedule_id, sequence, name,
		       to_char(starts_at, 'HH24:MI'), to_char(ends_at, 'HH24:MI'), kind
		  FROM bell_periods WHERE schedule_id = $1 ORDER BY sequence`, scheduleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Period
	for rows.Next() {
		var p Period
		if err := rows.Scan(&p.ID, &p.ScheduleID, &p.Sequence, &p.Name,
			&p.StartsAt, &p.EndsAt, &p.Kind); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *Repository) GetSchedule(ctx context.Context, tx pgx.Tx, id uuid.UUID, branchFilter *uuid.UUID) (*Schedule, error) {
	var s Schedule
	err := tx.QueryRow(ctx, `
		SELECT id, branch_id, session_id, name, is_default, created_at
		  FROM bell_schedules
		 WHERE id = $1 AND ($2::uuid IS NULL OR branch_id = $2)`, id, branchFilter,
	).Scan(&s.ID, &s.BranchID, &s.SessionID, &s.Name, &s.IsDefault, &s.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if s.Periods, err = r.Periods(ctx, tx, id); err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *Repository) CreateSchedule(ctx context.Context, tx pgx.Tx, branchID, sessionID uuid.UUID, req ScheduleRequest) (uuid.UUID, error) {
	// Only one default per branch and session; a new default demotes the old one
	// in the same statement so the partial unique index is never briefly violated.
	if req.IsDefault {
		if _, err := tx.Exec(ctx, `
			UPDATE bell_schedules SET is_default = false, updated_at = now()
			 WHERE branch_id = $1 AND session_id = $2 AND is_default`, branchID, sessionID); err != nil {
			return uuid.Nil, err
		}
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO bell_schedules (branch_id, session_id, name, is_default)
		VALUES ($1, $2, $3, $4) RETURNING id`,
		branchID, sessionID, req.Name, req.IsDefault).Scan(&id)
	return id, err
}

// ReplacePeriods rewrites a schedule's rows.
//
// Delete-then-insert rather than a diff: period ids are referenced by
// timetable_slots with ON DELETE CASCADE, so this is destructive by design and
// the service refuses it once slots exist. A partial diff would silently keep
// some lessons and drop others, which is worse than refusing.
func (r *Repository) ReplacePeriods(ctx context.Context, tx pgx.Tx, scheduleID uuid.UUID, periods []PeriodRequest) error {
	if _, err := tx.Exec(ctx, `DELETE FROM bell_periods WHERE schedule_id = $1`, scheduleID); err != nil {
		return err
	}
	for _, p := range periods {
		kind := p.Kind
		if kind == "" {
			kind = "teaching"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO bell_periods (schedule_id, sequence, name, starts_at, ends_at, kind)
			VALUES ($1, $2, $3, $4::time, $5::time, $6)`,
			scheduleID, p.Sequence, p.Name, p.StartsAt, p.EndsAt, kind); err != nil {
			return err
		}
	}
	return nil
}

func (r *Repository) SlotsUsingSchedule(ctx context.Context, tx pgx.Tx, scheduleID uuid.UUID) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `
		SELECT count(*) FROM timetable_slots t
		  JOIN bell_periods p ON p.id = t.period_id
		 WHERE p.schedule_id = $1`, scheduleID).Scan(&n)
	return n, err
}

func (r *Repository) DeleteSchedule(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	tag, err := tx.Exec(ctx, `DELETE FROM bell_schedules WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ─── the working week ────────────────────────────────────────────────────────

func (r *Repository) WorkingWeek(ctx context.Context, tx pgx.Tx, branchID, sessionID uuid.UUID) ([]WorkingDay, error) {
	rows, err := tx.Query(ctx, `
		SELECT w.day_of_week, w.schedule_id, s.name
		  FROM working_days w JOIN bell_schedules s ON s.id = w.schedule_id
		 WHERE w.branch_id = $1 AND w.session_id = $2
		 ORDER BY w.day_of_week`, branchID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []WorkingDay
	for rows.Next() {
		var d WorkingDay
		if err := rows.Scan(&d.DayOfWeek, &d.ScheduleID, &d.ScheduleName); err != nil {
			return nil, err
		}
		d.DayName = Weekday(d.DayOfWeek).String()
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *Repository) SetWorkingDay(ctx context.Context, tx pgx.Tx, branchID, sessionID uuid.UUID, day int, scheduleID *uuid.UUID) error {
	if scheduleID == nil {
		// Clearing a day is how a school drops Saturday. The FK from
		// timetable_slots does not cover this, so the service checks for lessons
		// first — a day cleared underneath a timetable would leave slots the
		// trigger would then refuse to update.
		_, err := tx.Exec(ctx, `
			DELETE FROM working_days
			 WHERE branch_id = $1 AND session_id = $2 AND day_of_week = $3`,
			branchID, sessionID, day)
		return err
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO working_days (branch_id, session_id, day_of_week, schedule_id)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (branch_id, session_id, day_of_week)
		DO UPDATE SET schedule_id = EXCLUDED.schedule_id`,
		branchID, sessionID, day, *scheduleID)
	return err
}

func (r *Repository) SlotsOnDay(ctx context.Context, tx pgx.Tx, branchID, sessionID uuid.UUID, day int) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `
		SELECT count(*) FROM timetable_slots
		 WHERE branch_id = $1 AND session_id = $2 AND day_of_week = $3`,
		branchID, sessionID, day).Scan(&n)
	return n, err
}

// ─── slots ───────────────────────────────────────────────────────────────────

const slotCols = `
	t.id, t.branch_id, t.session_id, t.section_id, COALESCE(c.name,''), COALESCE(sec.name,''),
	t.day_of_week, t.period_id, p.name, p.sequence,
	to_char(p.starts_at, 'HH24:MI'), to_char(p.ends_at, 'HH24:MI'),
	t.subject_id, sub.code, sub.name,
	t.teacher_id, COALESCE(trim(st.first_name || ' ' || COALESCE(st.last_name,'')), ''),
	COALESCE(t.room, '')`

const slotFrom = `
	  FROM timetable_slots t
	  JOIN bell_periods p ON p.id = t.period_id
	  JOIN sections sec   ON sec.id = t.section_id
	  JOIN classes c      ON c.id = sec.class_id
	  JOIN subjects sub   ON sub.id = t.subject_id
	  LEFT JOIN staff st  ON st.id = t.teacher_id`

func scanSlot(row pgx.Row) (*Slot, error) {
	var s Slot
	err := row.Scan(&s.ID, &s.BranchID, &s.SessionID, &s.SectionID, &s.ClassName, &s.SectionName,
		&s.DayOfWeek, &s.PeriodID, &s.PeriodName, &s.Sequence, &s.StartsAt, &s.EndsAt,
		&s.SubjectID, &s.SubjectCode, &s.SubjectName, &s.TeacherID, &s.TeacherName, &s.Room)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &s, err
}

func (r *Repository) SectionSlots(ctx context.Context, tx pgx.Tx, sectionID uuid.UUID) ([]Slot, error) {
	return r.slots(ctx, tx, `WHERE t.section_id = $1`, sectionID)
}

func (r *Repository) TeacherSlots(ctx context.Context, tx pgx.Tx, teacherID uuid.UUID) ([]Slot, error) {
	return r.slots(ctx, tx, `WHERE t.teacher_id = $1`, teacherID)
}

func (r *Repository) slots(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]Slot, error) {
	rows, err := tx.Query(ctx, `SELECT `+slotCols+slotFrom+` `+where+
		` ORDER BY t.day_of_week, p.sequence`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Slot
	for rows.Next() {
		s, err := scanSlot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

// UpsertSlot writes one lesson. The three clash indexes decide whether it stands.
func (r *Repository) UpsertSlot(ctx context.Context, tx pgx.Tx, req SlotRequest, by *uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO timetable_slots
		    (branch_id, session_id, section_id, day_of_week, period_id, subject_id, teacher_id, room, created_by)
		-- branch_id and session_id are overwritten by the trigger from the
		-- section; the placeholders exist only because the columns are NOT NULL.
		VALUES ('00000000-0000-0000-0000-000000000000'::uuid,
		        '00000000-0000-0000-0000-000000000000'::uuid,
		        $1, $2, $3, $4, $5, NULLIF(btrim($6), ''), $7)
		ON CONFLICT (section_id, day_of_week, period_id) DO UPDATE
		   SET subject_id = EXCLUDED.subject_id,
		       teacher_id = EXCLUDED.teacher_id,
		       room       = EXCLUDED.room,
		       updated_at = now()
		RETURNING id`,
		req.SectionID, req.DayOfWeek, req.PeriodID, req.SubjectID, req.TeacherID, req.Room, by,
	).Scan(&id)
	return id, err
}

func (r *Repository) DeleteSlot(ctx context.Context, tx pgx.Tx, id uuid.UUID, branchFilter *uuid.UUID) error {
	tag, err := tx.Exec(ctx, `
		DELETE FROM timetable_slots
		 WHERE id = $1 AND ($2::uuid IS NULL OR branch_id = $2)`, id, branchFilter)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ─── load ────────────────────────────────────────────────────────────────────

// TeacherLoad returns how many periods each teacher is assigned, and how many
// teaching slots the week contains — the denominator for "free periods".
func (r *Repository) TeacherLoad(ctx context.Context, tx pgx.Tx, branchID, sessionID uuid.UUID) (
	assigned map[string]int, names map[string]string, weekSlots int, err error) {

	assigned = map[string]int{}
	names = map[string]string{}

	rows, err := tx.Query(ctx, `
		SELECT s.id::text, trim(s.first_name || ' ' || COALESCE(s.last_name,'')),
		       (SELECT count(*) FROM timetable_slots t
		         WHERE t.teacher_id = s.id AND t.session_id = $2)
		  FROM staff s
		 WHERE s.branch_id = $1 AND s.date_of_leaving IS NULL
		 ORDER BY s.first_name`, branchID, sessionID)
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()

	for rows.Next() {
		var id, name string
		var n int
		if err := rows.Scan(&id, &name, &n); err != nil {
			return nil, nil, 0, err
		}
		names[id] = name
		assigned[id] = n
	}
	if err := rows.Err(); err != nil {
		return nil, nil, 0, err
	}

	// Teaching periods across the working week — the most any one teacher could
	// possibly be scheduled for.
	err = tx.QueryRow(ctx, `
		SELECT COALESCE(count(*), 0)
		  FROM working_days w
		  JOIN bell_periods p ON p.schedule_id = w.schedule_id
		 WHERE w.branch_id = $1 AND w.session_id = $2 AND p.kind = 'teaching'`,
		branchID, sessionID).Scan(&weekSlots)
	return assigned, names, weekSlots, err
}

// ─── 'own' scope ─────────────────────────────────────────────────────────────

// SectionsForUser is the 'own' join for this module: the sections a student is
// enrolled in, or that a parent's children are enrolled in.
func (r *Repository) SectionsForUser(ctx context.Context, tx pgx.Tx, userID, sessionID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT e.section_id
		  FROM student_enrollments e
		  JOIN students s ON s.id = e.student_id
		 WHERE e.session_id = $2
		   AND (s.user_id = $1
		        OR EXISTS (SELECT 1 FROM guardians g
		                    WHERE g.student_id = s.id AND g.user_id = $1))`, userID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// StaffIDForUser maps a login to its staff row, so a teacher can ask for "my"
// timetable without knowing their own staff id.
func (r *Repository) StaffIDForUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM staff WHERE user_id = $1`, userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return id, err
}

func (r *Repository) SectionLabel(ctx context.Context, tx pgx.Tx, sectionID uuid.UUID) (string, uuid.UUID, error) {
	var (
		label  string
		branch uuid.UUID
	)
	err := tx.QueryRow(ctx, `
		SELECT c.name || ' ' || s.name, c.branch_id
		  FROM sections s JOIN classes c ON c.id = s.class_id
		 WHERE s.id = $1`, sectionID).Scan(&label, &branch)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", uuid.Nil, ErrNotFound
	}
	return label, branch, err
}
