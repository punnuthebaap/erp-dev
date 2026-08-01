-- R4 stage 1: the timetable, and the clashes a database can refuse.
--
-- Timetable comes first in R4 because substitution, exams and the teacher app
-- all key off "who is teaching what, when". Building any of them on a timetable
-- kept in a spreadsheet means three modules that disagree with the spreadsheet
-- and with each other.
--
-- The shape of a school day is configuration, not code. Schools differ on
-- everything here and change it every year:
--
--   * how many periods, how long, and what the breaks are called
--   * whether Saturday is a half day, a full day, or nothing
--   * whether the bell schedule differs on exam days
--
-- So a day is a *bell schedule* a school edits, and the week is a mapping from
-- weekday to schedule. Neither is an enum, a constant, or a CHECK.

-- ─── bell schedules ──────────────────────────────────────────────────────────
--
-- A named shape for a day: "Regular", "Half Day", "Exam Day". Per branch,
-- because a chain's junior wing genuinely runs shorter periods than its senior
-- school, and per session, because the year a school lengthens its day should not
-- rewrite last year's timetable.
CREATE TABLE IF NOT EXISTS bell_schedules (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    branch_id  uuid NOT NULL REFERENCES branches(id) ON DELETE CASCADE,
    session_id uuid NOT NULL REFERENCES academic_sessions(id) ON DELETE CASCADE,

    name       text NOT NULL,
    -- The one used for a weekday with nothing more specific set.
    is_default boolean NOT NULL DEFAULT false,

    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT bell_schedules_name_uniq UNIQUE (branch_id, session_id, name)
);

-- One default per branch per session. Two would make "which shape is a Tuesday"
-- an ordering accident.
CREATE UNIQUE INDEX IF NOT EXISTS bell_schedules_one_default
    ON bell_schedules (branch_id, session_id)
    WHERE is_default;

-- The periods of one schedule, in order.
--
-- Breaks are rows here rather than gaps between rows. A gap cannot be named, cannot
-- be given a duration, and cannot be shown on a timetable — and "when is lunch"
-- is a question parents ask constantly.
CREATE TABLE IF NOT EXISTS bell_periods (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    schedule_id uuid NOT NULL REFERENCES bell_schedules(id) ON DELETE CASCADE,

    sequence    int  NOT NULL CHECK (sequence > 0),
    name        text NOT NULL,             -- 'Period 1', 'Lunch', 'Assembly'

    starts_at   time NOT NULL,
    ends_at     time NOT NULL,

    -- Only a teaching period can hold a subject. Assembly and lunch are on the
    -- timetable so it reads like the real day, but nothing can be scheduled into
    -- them — enforced by a trigger below rather than by whoever writes the UI.
    kind        text NOT NULL DEFAULT 'teaching'
                CHECK (kind IN ('teaching', 'break', 'assembly', 'activity')),

    created_at  timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT bell_periods_seq_uniq  UNIQUE (schedule_id, sequence),
    CONSTRAINT bell_periods_name_uniq UNIQUE (schedule_id, name),
    CONSTRAINT bell_periods_order_chk CHECK (ends_at > starts_at)
);

CREATE INDEX IF NOT EXISTS bell_periods_schedule_idx ON bell_periods (schedule_id, sequence);

-- ─── the working week ────────────────────────────────────────────────────────
--
-- Which weekday runs which schedule. A weekday with no row is not a working day,
-- which is how a five-day school, a six-day school and a school with alternate
-- Saturdays are all the same table rather than three special cases.
--
-- day_of_week follows ISO-8601 (1 = Monday … 7 = Sunday), matching Postgres
-- EXTRACT(ISODOW), so a date can be mapped to its schedule without a lookup
-- table of our own invention.
CREATE TABLE IF NOT EXISTS working_days (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    branch_id   uuid NOT NULL REFERENCES branches(id) ON DELETE CASCADE,
    session_id  uuid NOT NULL REFERENCES academic_sessions(id) ON DELETE CASCADE,

    day_of_week int  NOT NULL CHECK (day_of_week BETWEEN 1 AND 7),
    schedule_id uuid NOT NULL REFERENCES bell_schedules(id) ON DELETE RESTRICT,

    created_at  timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT working_days_uniq UNIQUE (branch_id, session_id, day_of_week)
);

-- ─── the timetable ───────────────────────────────────────────────────────────
--
-- One row is one section, in one period, on one weekday.
--
-- Keyed on the section rather than the class: two sections of Class IX are
-- taught by different teachers at the same time, which is the entire reason a
-- timetable is hard.
CREATE TABLE IF NOT EXISTS timetable_slots (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),

    -- Denormalised from the section so the clash indexes below can be simple and
    -- the hot query (one teacher's week) needs no join. Kept honest by a trigger.
    branch_id   uuid NOT NULL REFERENCES branches(id) ON DELETE CASCADE,
    session_id  uuid NOT NULL REFERENCES academic_sessions(id) ON DELETE CASCADE,

    section_id  uuid NOT NULL REFERENCES sections(id) ON DELETE CASCADE,
    day_of_week int  NOT NULL CHECK (day_of_week BETWEEN 1 AND 7),
    period_id   uuid NOT NULL REFERENCES bell_periods(id) ON DELETE CASCADE,

    subject_id  uuid NOT NULL REFERENCES subjects(id) ON DELETE RESTRICT,
    -- Null is legitimate and common: the slot exists, the teacher is not decided
    -- yet. A timetable that cannot be half-built is a timetable nobody can build.
    teacher_id  uuid REFERENCES staff(id) ON DELETE SET NULL,

    -- Free text rather than a rooms table. A rooms module is R9; forcing one now
    -- would make a school invent room records before it can enter a timetable.
    -- The clash rule below works on the string, which is what a school types.
    room        text,

    created_by  uuid,          -- control.users
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- ─── the three clashes, refused by the database ──────────────────────────────
--
-- These are unique indexes rather than service-layer checks for the same reason
-- the ledger's balance rule is a trigger: a timetable is edited by several people
-- at once in the week before term starts, and two concurrent writes that each
-- pass an application-side check will both commit. Only the database can
-- adjudicate that.

-- 1. A section cannot be in two lessons at once.
CREATE UNIQUE INDEX IF NOT EXISTS timetable_section_clash
    ON timetable_slots (section_id, day_of_week, period_id);

-- 2. A teacher cannot be in two rooms at once. The single most common real
--    error, and the one nobody notices until a Monday morning.
CREATE UNIQUE INDEX IF NOT EXISTS timetable_teacher_clash
    ON timetable_slots (teacher_id, day_of_week, period_id)
    WHERE teacher_id IS NOT NULL;

-- 3. A room cannot hold two sections at once. Case-insensitive and
--    whitespace-trimmed, because "Lab 1", "lab 1" and "Lab 1 " are the same room
--    to everybody except a database comparing strings.
CREATE UNIQUE INDEX IF NOT EXISTS timetable_room_clash
    ON timetable_slots (lower(btrim(room)), day_of_week, period_id)
    WHERE room IS NOT NULL AND btrim(room) <> '';

CREATE INDEX IF NOT EXISTS timetable_teacher_week_idx
    ON timetable_slots (teacher_id, day_of_week) WHERE teacher_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS timetable_section_idx
    ON timetable_slots (section_id, day_of_week);

-- ─── consistency the application must not be trusted with ────────────────────
--
-- Three things can be wrong in a way no unique index catches: a slot in a period
-- belonging to another branch's schedule, a slot on a day the school does not
-- work, and a lesson scheduled into lunch. All three produce a timetable that
-- looks fine in a list and is nonsense on a wall chart.
CREATE OR REPLACE FUNCTION timetable_slot_check() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    v_branch   uuid;
    v_session  uuid;
    v_kind     text;
    v_sched    uuid;
    v_day_sched uuid;
BEGIN
    -- branch and session come from the section, never from the caller: a body
    -- naming another branch would otherwise place a lesson in a campus the
    -- section does not belong to.
    SELECT c.branch_id, c.session_id INTO v_branch, v_session
      FROM sections s JOIN classes c ON c.id = s.class_id
     WHERE s.id = NEW.section_id;

    IF v_branch IS NULL THEN
        RAISE EXCEPTION 'unknown section %', NEW.section_id
            USING ERRCODE = 'foreign_key_violation';
    END IF;

    NEW.branch_id  := v_branch;
    NEW.session_id := v_session;

    SELECT p.kind, p.schedule_id INTO v_kind, v_sched
      FROM bell_periods p WHERE p.id = NEW.period_id;

    IF v_kind IS NULL THEN
        RAISE EXCEPTION 'unknown period %', NEW.period_id
            USING ERRCODE = 'foreign_key_violation';
    END IF;

    -- Nothing is taught during lunch.
    IF v_kind <> 'teaching' THEN
        RAISE EXCEPTION 'period % is a % and cannot hold a lesson', NEW.period_id, v_kind
            USING ERRCODE = 'check_violation';
    END IF;

    -- The period must belong to the schedule this branch actually runs on this
    -- weekday, which is also what stops a Saturday period appearing on a Tuesday.
    SELECT w.schedule_id INTO v_day_sched
      FROM working_days w
     WHERE w.branch_id = v_branch AND w.session_id = v_session
       AND w.day_of_week = NEW.day_of_week;

    IF v_day_sched IS NULL THEN
        RAISE EXCEPTION 'day % is not a working day for this branch', NEW.day_of_week
            USING ERRCODE = 'check_violation';
    END IF;

    IF v_day_sched <> v_sched THEN
        RAISE EXCEPTION 'that period belongs to a different bell schedule from the one this branch runs on day %',
            NEW.day_of_week
            USING ERRCODE = 'check_violation';
    END IF;

    NEW.updated_at := now();
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS timetable_slots_check ON timetable_slots;
CREATE TRIGGER timetable_slots_check
    BEFORE INSERT OR UPDATE ON timetable_slots
    FOR EACH ROW EXECUTE FUNCTION timetable_slot_check();

-- ─── seed: a schedule a school can start from ────────────────────────────────
--
-- Eight periods, an assembly, and a lunch — the shape of a typical Indian school
-- day. Seeded per branch and session so a new school has a working grid on day
-- one, and every row is editable: this is a starting point, not a standard.
DO $$
DECLARE
    b RECORD;
    v_session uuid;
    v_sched   uuid;
    d         int;
BEGIN
    SELECT id INTO v_session FROM academic_sessions WHERE is_active LIMIT 1;
    IF v_session IS NULL THEN
        RETURN;   -- a school with no session yet seeds this when it creates one
    END IF;

    FOR b IN SELECT id FROM branches WHERE is_active LOOP
        IF EXISTS (SELECT 1 FROM bell_schedules
                    WHERE branch_id = b.id AND session_id = v_session) THEN
            CONTINUE;
        END IF;

        INSERT INTO bell_schedules (branch_id, session_id, name, is_default)
        VALUES (b.id, v_session, 'Regular Day', true)
        RETURNING id INTO v_sched;

        INSERT INTO bell_periods (schedule_id, sequence, name, starts_at, ends_at, kind) VALUES
            (v_sched,  1, 'Assembly',  '07:45', '08:00', 'assembly'),
            (v_sched,  2, 'Period 1',  '08:00', '08:40', 'teaching'),
            (v_sched,  3, 'Period 2',  '08:40', '09:20', 'teaching'),
            (v_sched,  4, 'Period 3',  '09:20', '10:00', 'teaching'),
            (v_sched,  5, 'Short Break','10:00', '10:15', 'break'),
            (v_sched,  6, 'Period 4',  '10:15', '10:55', 'teaching'),
            (v_sched,  7, 'Period 5',  '10:55', '11:35', 'teaching'),
            (v_sched,  8, 'Lunch',     '11:35', '12:10', 'break'),
            (v_sched,  9, 'Period 6',  '12:10', '12:50', 'teaching'),
            (v_sched, 10, 'Period 7',  '12:50', '13:30', 'teaching'),
            (v_sched, 11, 'Period 8',  '13:30', '14:10', 'teaching');

        -- Monday to Saturday, which is the common Indian week. A five-day school
        -- deletes Saturday; nobody has to ask us to.
        FOR d IN 1..6 LOOP
            INSERT INTO working_days (branch_id, session_id, day_of_week, schedule_id)
            VALUES (b.id, v_session, d, v_sched)
            ON CONFLICT (branch_id, session_id, day_of_week) DO NOTHING;
        END LOOP;
    END LOOP;
END $$;
