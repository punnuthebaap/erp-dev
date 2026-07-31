-- R3 stage 3: what a student is charged, and why.
--
-- This layer answers "what does this child owe" as *data*, before any money has
-- moved. Stage 4 turns an assignment into invoices, and invoices into ledger
-- postings; nothing here touches ledger_entries.
--
-- The separation matters: a school edits its fee structure in March for the year
-- ahead, and that must not retroactively change what anybody has already been
-- billed. Structures are the plan; the ledger is the record.

-- ─── fee heads ───────────────────────────────────────────────────────────────
--
-- The things a school charges for: Tuition, Transport, Admission, Lab, Exam.
-- Deliberately a table, not an enum — every school's list differs and they add
-- to it mid-year.
CREATE TABLE IF NOT EXISTS fee_heads (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code        text NOT NULL,
    name        text NOT NULL,

    -- Which income account this head posts to. A code rather than an FK to
    -- ledger_accounts: the ledger is addressed by code everywhere else, and a
    -- school renaming an account must not break billing.
    --
    -- Most heads are just Fee Income. Transport or hostel can be split out when
    -- a school wants them visible separately in Money Map.
    income_account_code text NOT NULL DEFAULT '4000',

    -- Recurring heads (tuition) repeat every term; one-time heads (admission)
    -- are charged once, in whichever term the structure says.
    is_recurring boolean NOT NULL DEFAULT true,

    -- Refundable heads are a liability, not income — a security deposit is money
    -- the school is holding, not money it has earned. Stage 4 posts these to
    -- account 2100 regardless of income_account_code.
    is_refundable boolean NOT NULL DEFAULT false,

    is_active   boolean NOT NULL DEFAULT true,
    sort_order  int     NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT fee_heads_code_uniq UNIQUE (code)
);

-- ─── fee terms ───────────────────────────────────────────────────────────────
--
-- When money is due. Indian schools bill by term, quarter or month; the shape is
-- the same, so this is one table with a sequence rather than three modes.
--
-- Session-scoped: "Term 1" of 2026-27 is not "Term 1" of 2027-28, and last
-- year's due dates must stay answerable.
CREATE TABLE IF NOT EXISTS fee_terms (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id  uuid NOT NULL REFERENCES academic_sessions(id) ON DELETE CASCADE,
    name        text NOT NULL,
    sequence    int  NOT NULL,
    due_date    date NOT NULL,

    -- The date after which a late fee applies. Null = no late fee for this term.
    -- The late-fee *engine* is R8; carrying the date now means the schedule a
    -- school enters today is not lost when it ships.
    grace_until date,

    created_at  timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT fee_terms_seq_uniq  UNIQUE (session_id, sequence),
    CONSTRAINT fee_terms_name_uniq UNIQUE (session_id, name),
    CONSTRAINT fee_terms_grace_after_due CHECK (grace_until IS NULL OR grace_until >= due_date)
);

CREATE INDEX IF NOT EXISTS fee_terms_session_idx ON fee_terms (session_id, sequence);

-- ─── fee structures ──────────────────────────────────────────────────────────
--
-- A named plan: "Class IX Regular", "Class IX RTE", "Staff Ward". A class does
-- not have one fee — it has several, and which one a child is on is a decision
-- about that child.
CREATE TABLE IF NOT EXISTS fee_structures (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    branch_id   uuid NOT NULL REFERENCES branches(id) ON DELETE RESTRICT,
    session_id  uuid NOT NULL REFERENCES academic_sessions(id) ON DELETE RESTRICT,

    -- Null class_id = available to any class in the branch (a transport plan, a
    -- staff-ward concession plan). Otherwise it is offered for that class.
    class_id    uuid REFERENCES classes(id) ON DELETE RESTRICT,

    name        text NOT NULL,

    -- Once a structure has been assigned and billed, editing its amounts would
    -- silently disagree with invoices already raised. Publishing freezes it;
    -- changing published amounts means a new structure and a re-assignment.
    is_published boolean NOT NULL DEFAULT false,
    is_active    boolean NOT NULL DEFAULT true,

    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT fee_structures_name_uniq UNIQUE (session_id, branch_id, name)
);

CREATE INDEX IF NOT EXISTS fee_structures_class_idx ON fee_structures (class_id, session_id)
    WHERE is_active;

-- One amount per (structure, head, term). This shape is what lets "Tuition
-- ₹5,000 every term" and "Admission ₹10,000 once, in Term 1" live in one table.
CREATE TABLE IF NOT EXISTS fee_structure_items (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    structure_id uuid NOT NULL REFERENCES fee_structures(id) ON DELETE CASCADE,
    fee_head_id  uuid NOT NULL REFERENCES fee_heads(id) ON DELETE RESTRICT,
    term_id      uuid NOT NULL REFERENCES fee_terms(id) ON DELETE RESTRICT,

    amount       numeric(14,2) NOT NULL,

    created_at   timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT fee_items_uniq UNIQUE (structure_id, fee_head_id, term_id),
    -- Zero is allowed (a head listed at nil for one term); negative is not. A
    -- negative charge is a concession, and concessions have their own table so
    -- the school can see what it gave away.
    CONSTRAINT fee_items_non_negative CHECK (amount >= 0)
);

CREATE INDEX IF NOT EXISTS fee_items_structure_idx ON fee_structure_items (structure_id);

-- ─── assignment ──────────────────────────────────────────────────────────────
--
-- Keyed on the ENROLMENT, not the student. A student's class is a row in
-- student_enrollments per session, so keying here is what makes "what did this
-- child pay in Class VIII" answerable after they have moved to Class IX — and
-- it means a mid-year transfer cannot silently rewrite last term's bill.
CREATE TABLE IF NOT EXISTS fee_assignments (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    enrollment_id uuid NOT NULL REFERENCES student_enrollments(id) ON DELETE CASCADE,
    structure_id  uuid NOT NULL REFERENCES fee_structures(id) ON DELETE RESTRICT,

    assigned_on   date NOT NULL DEFAULT current_date,
    assigned_by   uuid,          -- control.users; no FK, may be another database
    created_at    timestamptz NOT NULL DEFAULT now(),

    -- One structure per enrolment. A child on two plans has an ambiguous bill,
    -- and "which one wins" is not a question anybody should have to answer at a
    -- fee counter.
    CONSTRAINT fee_assignments_uniq UNIQUE (enrollment_id)
);

CREATE INDEX IF NOT EXISTS fee_assignments_structure_idx ON fee_assignments (structure_id);

-- ─── concessions ─────────────────────────────────────────────────────────────
--
-- A per-student reduction: sibling discount, staff ward, RTE, merit scholarship,
-- or a one-off the principal agreed to.
--
-- Modelled as its own row rather than as a smaller amount on the assignment,
-- because "what did this school give away this year, and to whom" is a question
-- the owner asks every year and a netted-down figure cannot answer. Stage 4
-- posts these to an expense account for the same reason.
CREATE TABLE IF NOT EXISTS fee_concessions (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    assignment_id uuid NOT NULL REFERENCES fee_assignments(id) ON DELETE CASCADE,

    -- Null head = applies to the whole bill. Otherwise it reduces one head only,
    -- which is the common case: transport waived, tuition unchanged.
    fee_head_id   uuid REFERENCES fee_heads(id) ON DELETE RESTRICT,
    -- Null term = every term.
    term_id       uuid REFERENCES fee_terms(id) ON DELETE RESTRICT,

    reason        text NOT NULL,

    -- Exactly one of these. Percentage is stored so that a mid-year fee revision
    -- carries the discount with it; a flat amount does not.
    amount        numeric(14,2),
    percent       numeric(5,2),

    approved_by   uuid,          -- control.users
    created_at    timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT fee_concessions_one_kind CHECK (
        (amount IS NOT NULL AND percent IS NULL AND amount > 0) OR
        (percent IS NOT NULL AND amount IS NULL AND percent > 0 AND percent <= 100)
    )
);

CREATE INDEX IF NOT EXISTS fee_concessions_assignment_idx ON fee_concessions (assignment_id);

-- ─── seed: the heads every Indian school starts with ─────────────────────────
INSERT INTO fee_heads (code, name, is_recurring, is_refundable, income_account_code, sort_order) VALUES
    ('TUITION',   'Tuition Fee',      true,  false, '4000', 10),
    ('ADMISSION', 'Admission Fee',    false, false, '4000', 20),
    ('EXAM',      'Examination Fee',  true,  false, '4000', 30),
    ('TRANSPORT', 'Transport Fee',    true,  false, '4000', 40),
    ('LAB',       'Laboratory Fee',   true,  false, '4000', 50),
    ('LIBRARY',   'Library Fee',      true,  false, '4000', 60),
    ('ACTIVITY',  'Activity Fee',     true,  false, '4000', 70),
    -- Refundable: this is money held, not earned. Posts to 2100, not to income.
    ('CAUTION',   'Caution Deposit',  false, true,  '2100', 80)
ON CONFLICT (code) DO NOTHING;
