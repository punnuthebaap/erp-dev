-- R1: the academic core every later module keys off.
--
-- Shape: School (this schema) → Branch → Class → Section → Student.
-- A student's class/section is NOT stored on the student — it lives in
-- student_enrollments, one row per academic session. That is what makes
-- promotion, repetition and mid-year transfers expressible, and what lets
-- "which section was Aarav in during 2025-26" stay answerable forever.

-- ─── academic calendar ───────────────────────────────────────────────────────

CREATE TABLE IF NOT EXISTS academic_sessions (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text        NOT NULL,              -- '2026-27'
    start_date date        NOT NULL,
    end_date   date        NOT NULL,
    is_active  boolean     NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT academic_sessions_name_uniq UNIQUE (name),
    CONSTRAINT academic_sessions_dates_chk  CHECK (end_date > start_date)
);

-- Exactly one active session at a time: everything that does not specify a
-- session explicitly (attendance, fee generation, marks entry) resolves to it,
-- so two actives would silently split a school's data in half.
CREATE UNIQUE INDEX IF NOT EXISTS academic_sessions_one_active
    ON academic_sessions ((is_active)) WHERE is_active;

-- ─── organisation ────────────────────────────────────────────────────────────

CREATE TABLE IF NOT EXISTS departments (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text        NOT NULL,
    code       text,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT departments_name_uniq UNIQUE (name)
);

CREATE TABLE IF NOT EXISTS designations (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT designations_name_uniq UNIQUE (name)
);

-- ─── staff ───────────────────────────────────────────────────────────────────

CREATE TABLE IF NOT EXISTS staff (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    branch_id      uuid        NOT NULL REFERENCES branches(id) ON DELETE RESTRICT,
    -- Links to control.users. Not an FK: that table lives in another schema and
    -- a staff record legitimately exists before a login is provisioned.
    user_id        uuid,
    employee_code  text        NOT NULL,
    first_name     text        NOT NULL,
    last_name      text,
    gender         text        CHECK (gender IN ('male', 'female', 'other')),
    date_of_birth  date,
    date_of_joining date,
    date_of_leaving date,
    department_id  uuid REFERENCES departments(id) ON DELETE SET NULL,
    designation_id uuid REFERENCES designations(id) ON DELETE SET NULL,
    qualification  text,
    experience_years numeric(4,1),
    phone          text,
    email          citext,
    blood_group    text,
    marital_status text,
    address        text,
    city           text,
    state          text,
    pincode        text,
    photo_key      text,                          -- object-storage key, never a URL
    -- Aadhaar and bank details are PII beyond the rest; stored encrypted at rest
    -- in a later migration once the KMS story exists. Placeholder columns avoid
    -- a table rewrite then.
    meta           jsonb       NOT NULL DEFAULT '{}'::jsonb,
    status         text        NOT NULL DEFAULT 'active'
                   CHECK (status IN ('active', 'on_leave', 'suspended', 'left')),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT staff_employee_code_uniq UNIQUE (employee_code)
);

CREATE INDEX IF NOT EXISTS staff_branch_idx ON staff (branch_id) WHERE status <> 'left';
CREATE INDEX IF NOT EXISTS staff_name_idx   ON staff (lower(first_name), lower(last_name));

-- ─── academic structure ──────────────────────────────────────────────────────

CREATE TABLE IF NOT EXISTS classes (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    branch_id  uuid        NOT NULL REFERENCES branches(id) ON DELETE CASCADE,
    session_id uuid        NOT NULL REFERENCES academic_sessions(id) ON DELETE CASCADE,
    name       text        NOT NULL,              -- 'VIII', 'Nursery'
    -- Numeric ordering so "next class" for promotion is arithmetic, not a
    -- lookup table of Roman numerals. Nursery/LKG/UKG get 0, -1, -2.
    level      int         NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT classes_uniq UNIQUE (branch_id, session_id, name)
);

CREATE TABLE IF NOT EXISTS sections (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    class_id         uuid        NOT NULL REFERENCES classes(id) ON DELETE CASCADE,
    name             text        NOT NULL,        -- 'A', 'B'
    capacity         int         CHECK (capacity IS NULL OR capacity > 0),
    class_teacher_id uuid REFERENCES staff(id) ON DELETE SET NULL,
    room             text,
    created_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT sections_uniq UNIQUE (class_id, name)
);

CREATE TABLE IF NOT EXISTS subjects (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    branch_id  uuid        NOT NULL REFERENCES branches(id) ON DELETE CASCADE,
    code       text        NOT NULL,
    name       text        NOT NULL,
    type       text        NOT NULL DEFAULT 'core'
               CHECK (type IN ('core', 'elective', 'co_scholastic', 'language')),
    -- Co-scholastic subjects carry no marks but do carry HPC descriptors (R7).
    is_graded  boolean     NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT subjects_code_uniq UNIQUE (branch_id, code)
);

-- section_id NULL means "this subject applies to every section of the class";
-- a row with a section_id overrides it for that section (different teacher, or
-- an elective only some sections take).
CREATE TABLE IF NOT EXISTS class_subjects (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    class_id    uuid NOT NULL REFERENCES classes(id) ON DELETE CASCADE,
    subject_id  uuid NOT NULL REFERENCES subjects(id) ON DELETE CASCADE,
    teacher_id  uuid REFERENCES staff(id) ON DELETE SET NULL,
    section_id  uuid REFERENCES sections(id) ON DELETE CASCADE,
    is_optional boolean NOT NULL DEFAULT false
);

-- A PRIMARY KEY cannot contain an expression, so uniqueness across the nullable
-- section_id is enforced by an index instead. Without the COALESCE, Postgres
-- treats NULLs as distinct and the same subject could be attached to a class
-- many times over.
CREATE UNIQUE INDEX IF NOT EXISTS class_subjects_uniq ON class_subjects (
    class_id, subject_id,
    COALESCE(section_id, '00000000-0000-0000-0000-000000000000'::uuid)
);

-- ─── students ────────────────────────────────────────────────────────────────

CREATE TABLE IF NOT EXISTS student_categories (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text NOT NULL,                     -- General, OBC, SC, ST, EWS, RTE
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT student_categories_name_uniq UNIQUE (name)
);

CREATE TABLE IF NOT EXISTS houses (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    branch_id  uuid NOT NULL REFERENCES branches(id) ON DELETE CASCADE,
    name       text NOT NULL,
    colour     text,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT houses_uniq UNIQUE (branch_id, name)
);

CREATE TABLE IF NOT EXISTS students (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    branch_id      uuid        NOT NULL REFERENCES branches(id) ON DELETE RESTRICT,
    user_id        uuid,                          -- control.users, provisioned separately
    admission_no   text        NOT NULL,
    admission_date date,
    first_name     text        NOT NULL,
    last_name      text,
    gender         text        CHECK (gender IN ('male', 'female', 'other')),
    date_of_birth  date,
    blood_group    text,
    category_id    uuid REFERENCES student_categories(id) ON DELETE SET NULL,
    house_id       uuid REFERENCES houses(id) ON DELETE SET NULL,
    religion       text,
    nationality    text DEFAULT 'Indian',
    mother_tongue  text,
    -- Government identifiers. APAAR becomes mandatory for Class 9/11 registration
    -- and Class 10/12 boards from 2026 — see the Compliance Autopilot feature (R7).
    apaar_id       text,
    udise_pen      text,
    phone          text,
    email          citext,
    address        text,
    city           text,
    state          text,
    pincode        text,
    photo_key      text,
    -- Prior school, medical notes, transport/hostel opt-ins and any school-specific
    -- custom admission fields. JSONB because every school's form differs; promoted
    -- to real columns only when a query needs to filter on them.
    meta           jsonb       NOT NULL DEFAULT '{}'::jsonb,
    status         text        NOT NULL DEFAULT 'active'
                   CHECK (status IN ('active', 'inactive', 'alumni', 'transferred', 'left')),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT students_admission_no_uniq UNIQUE (admission_no)
);

CREATE INDEX IF NOT EXISTS students_branch_idx ON students (branch_id) WHERE status = 'active';
CREATE INDEX IF NOT EXISTS students_name_idx   ON students (lower(first_name), lower(last_name));
CREATE INDEX IF NOT EXISTS students_apaar_idx  ON students (apaar_id) WHERE apaar_id IS NOT NULL;

-- One row per student per session. This is the table attendance, fees, exams and
-- report cards all join through.
CREATE TABLE IF NOT EXISTS student_enrollments (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    student_id  uuid        NOT NULL REFERENCES students(id) ON DELETE CASCADE,
    session_id  uuid        NOT NULL REFERENCES academic_sessions(id) ON DELETE RESTRICT,
    class_id    uuid        NOT NULL REFERENCES classes(id) ON DELETE RESTRICT,
    section_id  uuid        NOT NULL REFERENCES sections(id) ON DELETE RESTRICT,
    roll_no     text,
    status      text        NOT NULL DEFAULT 'enrolled'
                CHECK (status IN ('enrolled', 'promoted', 'retained', 'left', 'transferred')),
    enrolled_on date        NOT NULL DEFAULT current_date,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT student_enrollments_uniq UNIQUE (student_id, session_id)
);

CREATE INDEX IF NOT EXISTS enrollments_section_idx ON student_enrollments (section_id, status);
CREATE INDEX IF NOT EXISTS enrollments_session_idx ON student_enrollments (session_id, class_id);
-- Roll numbers are unique within a section, but only among enrolled students —
-- a student who left should not block their old roll number.
CREATE UNIQUE INDEX IF NOT EXISTS enrollments_roll_uniq
    ON student_enrollments (section_id, roll_no)
    WHERE roll_no IS NOT NULL AND status = 'enrolled';

CREATE TABLE IF NOT EXISTS guardians (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    student_id   uuid        NOT NULL REFERENCES students(id) ON DELETE CASCADE,
    user_id      uuid,                            -- the parent's login, if provisioned
    relation     text        NOT NULL
                 CHECK (relation IN ('father', 'mother', 'guardian')),
    name         text        NOT NULL,
    phone        text,
    email        citext,
    occupation   text,
    annual_income numeric(12,2),
    education    text,
    photo_key    text,
    -- The one contacted first for absence alerts and fee reminders, and whose
    -- login sees this child in the parent app.
    is_primary   boolean     NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS guardians_student_idx ON guardians (student_id);
CREATE INDEX IF NOT EXISTS guardians_phone_idx   ON guardians (phone) WHERE phone IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS guardians_one_primary
    ON guardians (student_id) WHERE is_primary;

-- Seed the categories every Indian school needs on day one.
INSERT INTO student_categories (name) VALUES
    ('General'), ('OBC'), ('SC'), ('ST'), ('EWS'), ('RTE')
ON CONFLICT (name) DO NOTHING;
