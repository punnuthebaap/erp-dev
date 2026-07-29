-- R2: attendance.
--
-- This is the highest-volume table in the product. A 5,000-student school taking
-- period-wise attendance writes 5,000 x 8 x ~220 school days = ~8.8M rows a year,
-- per school. Daily-only is ~1.1M. Either way it dwarfs everything else in the
-- schema, and every query against it is bounded by a date range.
--
-- So it is partitioned by month from the very first migration, while it is still
-- empty. Migration control/000003 exists only because audit_log was not, and the
-- repair (detach default -> re-route rows -> reattach) is not something anyone
-- wants to run against 9M rows in a live school.

-- ─── the partition helper, per schema ────────────────────────────────────────
--
-- control.ensure_monthly_partitions is not visible here: a tenant transaction
-- runs with search_path = <schema>, public, and control is on neither. Defining
-- it per schema keeps each school self-contained, which is what makes promoting
-- one to its own database (Bridge/Silo tier) a DSN change and nothing more.
--
-- plpgsql resolves %I at execution time against the caller's search_path, so the
-- same function body works whichever schema it lives in.
CREATE OR REPLACE FUNCTION ensure_monthly_partitions(p_table text, p_months int DEFAULT 3)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    i int;
    start_date date;
    end_date   date;
    part_name  text;
BEGIN
    FOR i IN 0..p_months LOOP
        start_date := date_trunc('month', now())::date + (i || ' month')::interval;
        end_date   := start_date + interval '1 month';
        part_name  := format('%s_%s', p_table, to_char(start_date, 'YYYYMM'));

        IF NOT EXISTS (
            SELECT 1 FROM pg_class c
            JOIN pg_namespace n ON n.oid = c.relnamespace
            WHERE c.relname = part_name
              AND n.nspname = current_schema()
        ) THEN
            EXECUTE format(
                'CREATE TABLE %I PARTITION OF %I FOR VALUES FROM (%L) TO (%L)',
                part_name, p_table, start_date, end_date
            );
        END IF;
    END LOOP;
END $$;

-- ─── holidays ────────────────────────────────────────────────────────────────
--
-- Attendance is only meaningful against a working calendar. Without this table
-- "attendance %" silently counts Sundays and Diwali as absences, and every
-- report the school shows a parent is wrong.
CREATE TABLE IF NOT EXISTS holidays (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    branch_id   uuid        NOT NULL REFERENCES branches(id) ON DELETE CASCADE,
    session_id  uuid        NOT NULL REFERENCES academic_sessions(id) ON DELETE CASCADE,
    date        date        NOT NULL,
    name        text        NOT NULL,
    type        text        NOT NULL DEFAULT 'holiday'
                CHECK (type IN ('holiday', 'weekly_off', 'exam', 'event', 'vacation')),
    -- 'event' days are working days that just look different on the calendar;
    -- attendance is still expected on them.
    is_working  boolean     NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT holidays_uniq UNIQUE (branch_id, date)
);

CREATE INDEX IF NOT EXISTS holidays_session_idx ON holidays (session_id, date);

-- Which weekdays this branch does not run. 0 = Sunday .. 6 = Saturday.
-- Stored per branch because second-Saturday and six-day weeks are both common,
-- and a chain can have branches on different patterns.
CREATE TABLE IF NOT EXISTS attendance_settings (
    branch_id       uuid PRIMARY KEY REFERENCES branches(id) ON DELETE CASCADE,
    weekly_offs     smallint[]  NOT NULL DEFAULT '{0}',
    -- 'daily' = one mark per student per day. 'period' = one per subject period.
    -- Switching mid-session is allowed; old rows keep the period they were
    -- written with, which is why period is part of the key rather than a mode flag.
    mode            text        NOT NULL DEFAULT 'daily'
                    CHECK (mode IN ('daily', 'period')),
    periods_per_day smallint    NOT NULL DEFAULT 8 CHECK (periods_per_day BETWEEN 1 AND 16),
    -- Absence alerts to the primary guardian, sent by the notification worker.
    notify_absent   boolean     NOT NULL DEFAULT true,
    notify_after    time        NOT NULL DEFAULT '10:30',
    updated_at      timestamptz NOT NULL DEFAULT now()
);

-- ─── student attendance ──────────────────────────────────────────────────────
--
-- Keyed on the enrolment, not the student. A student who transfers section
-- mid-year gets a new enrolment row, and their attendance follows the enrolment
-- it was actually taken under — so the old section's register does not silently
-- rewrite itself.
--
-- period 0 means "whole day" in daily mode; 1..n are real periods. Keeping it in
-- the primary key rather than using two tables means a school can switch modes
-- without a migration, and a report that sums both is one query.
CREATE TABLE IF NOT EXISTS student_attendance (
    attendance_date date        NOT NULL,
    enrollment_id   uuid        NOT NULL REFERENCES student_enrollments(id) ON DELETE CASCADE,
    period          smallint    NOT NULL DEFAULT 0 CHECK (period BETWEEN 0 AND 16),
    -- Denormalised from the enrolment so the register query ("section X on date Y")
    -- never joins. At 9M rows that join is the difference between 20ms and 2s.
    section_id      uuid        NOT NULL REFERENCES sections(id) ON DELETE CASCADE,
    status          text        NOT NULL
                    CHECK (status IN ('present', 'absent', 'late', 'half_day', 'leave', 'excused')),
    subject_id      uuid REFERENCES subjects(id) ON DELETE SET NULL,
    remarks         text,
    -- Who marked it and how. Biometric and import rows must be distinguishable
    -- from a teacher's tap, because only one of those is worth disputing.
    source          text        NOT NULL DEFAULT 'web'
                    CHECK (source IN ('web', 'mobile', 'biometric', 'import', 'auto')),
    marked_by       uuid,                          -- control.users; cross-schema, so not an FK
    marked_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (attendance_date, enrollment_id, period)
) PARTITION BY RANGE (attendance_date);

-- The register screen: one section, one date. Leading section_id because the
-- date is already narrowed to a single partition by the time this is consulted.
CREATE INDEX IF NOT EXISTS student_attendance_section_idx
    ON student_attendance (section_id, attendance_date, period);

-- The parent/student view and every percentage report: one child, a date range.
CREATE INDEX IF NOT EXISTS student_attendance_enrollment_idx
    ON student_attendance (enrollment_id, attendance_date);

-- Absentee lists and the notification job, which only ever want the non-present
-- rows. Partial, because ~95% of rows are 'present' and indexing them is waste.
CREATE INDEX IF NOT EXISTS student_attendance_absent_idx
    ON student_attendance (attendance_date, section_id)
    WHERE status IN ('absent', 'late', 'half_day');

-- A DEFAULT partition is a safety net, not a destination. Rows only land here if
-- the monthly job has failed for four months straight; a row in here is a page,
-- not a shrug.
CREATE TABLE IF NOT EXISTS student_attendance_default
    PARTITION OF student_attendance DEFAULT;

SELECT ensure_monthly_partitions('student_attendance', 3);

-- ─── staff attendance ────────────────────────────────────────────────────────
--
-- Deliberately NOT partitioned: ~200 staff x 300 days is 60k rows a year, which
-- is three orders of magnitude smaller than the student table. Partitioning it
-- would add maintenance for no gain. R4 payroll reads it by month.
CREATE TABLE IF NOT EXISTS staff_attendance (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    staff_id        uuid        NOT NULL REFERENCES staff(id) ON DELETE CASCADE,
    branch_id       uuid        NOT NULL REFERENCES branches(id) ON DELETE CASCADE,
    attendance_date date        NOT NULL,
    status          text        NOT NULL
                    CHECK (status IN ('present', 'absent', 'late', 'half_day', 'leave', 'on_duty', 'holiday')),
    check_in        time,
    check_out       time,
    -- Derived on write so payroll and the monthly report never recompute it, and
    -- so a corrected check_out does not silently change a signed-off month.
    worked_minutes  int,
    remarks         text,
    source          text        NOT NULL DEFAULT 'web'
                    CHECK (source IN ('web', 'mobile', 'biometric', 'import', 'auto')),
    marked_by       uuid,
    marked_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT staff_attendance_uniq UNIQUE (staff_id, attendance_date)
);

CREATE INDEX IF NOT EXISTS staff_attendance_branch_idx
    ON staff_attendance (branch_id, attendance_date);

-- Default weekly off for every existing branch, so a freshly migrated school can
-- take attendance without visiting a settings screen first.
INSERT INTO attendance_settings (branch_id)
SELECT id FROM branches
ON CONFLICT (branch_id) DO NOTHING;
