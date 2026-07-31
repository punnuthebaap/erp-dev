-- R3 stage 4: turning the plan into money.
--
-- Stage 3 answered "what does this child owe" as data. This stage makes it real:
-- an invoice freezes one term's demand, a payment settles invoices, and both
-- post through the double-entry ledger so Money Map, Passbook and the dues
-- report are three views of one truth rather than three tallies that disagree.
--
-- Two ideas run through the whole file:
--
--   1. **Freeze at issue.** An invoice copies the amounts, the head names and the
--      ledger accounts as they were the day it was raised. A school renaming
--      "Tuition Fee" to "Academic Fee" in November must not change what a receipt
--      printed in April says it was for.
--
--   2. **Cancel, never delete.** A parent holds a printout. Rows here are
--      append-only in the same way ledger_entries is: a mistake is corrected by a
--      cancellation that reverses its posting, so both the error and its fix stay
--      on the record.

-- ─── invoices ────────────────────────────────────────────────────────────────
--
-- One invoice per (assignment, term). That grain is deliberate: a term is what a
-- school bills and what a parent pays, and keying on the assignment rather than
-- the student keeps last year's invoice answerable after a promotion.
CREATE TABLE IF NOT EXISTS fee_invoices (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),

    -- Denormalised from the enrolment so the two hot queries — a branch's dues
    -- register, one student's passbook — need no join. Both are immutable facts
    -- about the invoice, not live lookups: a student who transfers branches next
    -- year does not move the invoice their parent already paid.
    branch_id     uuid NOT NULL REFERENCES branches(id) ON DELETE RESTRICT,
    student_id    uuid NOT NULL REFERENCES students(id) ON DELETE RESTRICT,
    session_id    uuid NOT NULL REFERENCES academic_sessions(id) ON DELETE RESTRICT,

    assignment_id uuid NOT NULL REFERENCES fee_assignments(id) ON DELETE RESTRICT,
    enrollment_id uuid NOT NULL REFERENCES student_enrollments(id) ON DELETE RESTRICT,
    term_id       uuid NOT NULL REFERENCES fee_terms(id) ON DELETE RESTRICT,

    -- Snapshots, for the same reason the line snapshots exist below.
    term_name     text NOT NULL,
    term_sequence int  NOT NULL,

    issue_date    date NOT NULL DEFAULT current_date,
    due_date      date NOT NULL,

    gross         numeric(14,2) NOT NULL CHECK (gross >= 0),
    concession    numeric(14,2) NOT NULL DEFAULT 0 CHECK (concession >= 0),
    -- Always gross - concession, asserted rather than trusted: the split is what
    -- tells a school what it gave away, and a net that does not reconcile makes
    -- that number meaningless.
    net           numeric(14,2) NOT NULL CHECK (net >= 0),

    status        text NOT NULL DEFAULT 'issued'
                  CHECK (status IN ('issued', 'cancelled')),
    cancelled_reason text,

    -- The posting this invoice created. Null only in the instant between insert
    -- and post, inside one transaction.
    ledger_txn_id uuid REFERENCES ledger_transactions(id) ON DELETE RESTRICT,

    created_by    uuid,          -- control.users; no FK, may be another database
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT fee_invoices_net_chk CHECK (net = gross - concession)
);

-- One live invoice per term per student. Partial, so a cancelled invoice can be
-- re-raised after a correction — which is the whole point of cancelling rather
-- than deleting. This is also what makes invoice generation idempotent: running
-- it twice for a section raises nothing the second time.
CREATE UNIQUE INDEX IF NOT EXISTS fee_invoices_live_uniq
    ON fee_invoices (assignment_id, term_id)
    WHERE status = 'issued';

CREATE INDEX IF NOT EXISTS fee_invoices_student_idx ON fee_invoices (student_id, term_sequence);
CREATE INDEX IF NOT EXISTS fee_invoices_due_idx     ON fee_invoices (branch_id, due_date)
    WHERE status = 'issued';

-- One line per head, snapshotted.
--
-- head_code, head_name and account_code are copied rather than joined because a
-- receipt is a historical document. The school may rename the head, retire it,
-- or point it at a different income account next year; none of that may change
-- what a parent was told they were paying for.
CREATE TABLE IF NOT EXISTS fee_invoice_lines (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id   uuid NOT NULL REFERENCES fee_invoices(id) ON DELETE CASCADE,
    fee_head_id  uuid NOT NULL REFERENCES fee_heads(id) ON DELETE RESTRICT,

    head_code    text NOT NULL,
    head_name    text NOT NULL,
    -- Where this head's money is earned. A refundable head carries 2100 here:
    -- a caution deposit is a liability, not income, and freezing the account at
    -- issue means a later edit to the head cannot retro-book it as revenue.
    account_code text NOT NULL,

    gross        numeric(14,2) NOT NULL CHECK (gross >= 0),
    concession   numeric(14,2) NOT NULL DEFAULT 0 CHECK (concession >= 0),
    net          numeric(14,2) NOT NULL CHECK (net >= 0),

    CONSTRAINT fee_invoice_lines_uniq    UNIQUE (invoice_id, fee_head_id),
    CONSTRAINT fee_invoice_lines_net_chk CHECK (net = gross - concession)
);

CREATE INDEX IF NOT EXISTS fee_invoice_lines_invoice_idx ON fee_invoice_lines (invoice_id);

-- ─── payments ────────────────────────────────────────────────────────────────
--
-- Money actually received. The receipt number is the school's own — built from
-- its configured format in fee_settings — because that string is what a parent
-- quotes back on the phone and what an auditor asks for by name.
CREATE TABLE IF NOT EXISTS fee_payments (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),

    branch_id     uuid NOT NULL REFERENCES branches(id) ON DELETE RESTRICT,
    student_id    uuid NOT NULL REFERENCES students(id) ON DELETE RESTRICT,
    session_id    uuid NOT NULL REFERENCES academic_sessions(id) ON DELETE RESTRICT,
    enrollment_id uuid REFERENCES student_enrollments(id) ON DELETE RESTRICT,

    receipt_no    text NOT NULL,
    receipt_date  date NOT NULL DEFAULT current_date,

    -- The mode as configured, plus a snapshot of what it was called. The FK keeps
    -- reporting by mode honest; the snapshot keeps the receipt readable after a
    -- school deactivates "Paytm QR" two years later.
    payment_mode_id uuid NOT NULL REFERENCES payment_modes(id) ON DELETE RESTRICT,
    mode_code     text NOT NULL,
    mode_name     text NOT NULL,
    -- Which ledger account the money landed in, frozen at collection.
    account_code  text NOT NULL,

    amount        numeric(14,2) NOT NULL CHECK (amount > 0),

    -- Cheque number, UPI reference, gateway payment id. Required exactly when the
    -- school's payment_modes row says requires_reference — enforced in the
    -- service, since only the mode row knows.
    reference     text,
    remarks       text,

    status        text NOT NULL DEFAULT 'posted'
                  CHECK (status IN ('posted', 'cancelled')),
    cancelled_reason text,
    cancelled_at  timestamptz,

    ledger_txn_id  uuid REFERENCES ledger_transactions(id) ON DELETE RESTRICT,
    -- The reversal posted when this payment was cancelled. Keeping both ids means
    -- "what happened to receipt 42" is answerable without searching the ledger.
    reversal_txn_id uuid REFERENCES ledger_transactions(id) ON DELETE RESTRICT,

    -- Stage 5 collects online, where a gateway may deliver the same webhook
    -- twice. A unique key here is what makes "credit this payment" safe to retry;
    -- counter collections leave it null.
    idempotency_key text,

    collected_by  uuid,          -- control.users
    created_at    timestamptz NOT NULL DEFAULT now(),

    -- Receipt numbers are unique per branch, not per school: a chain's campuses
    -- number their own books, which is exactly why fee_settings.receipt_next_seq
    -- is per branch.
    CONSTRAINT fee_payments_receipt_uniq UNIQUE (branch_id, receipt_no)
);

CREATE UNIQUE INDEX IF NOT EXISTS fee_payments_idempotency_uniq
    ON fee_payments (idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE INDEX IF NOT EXISTS fee_payments_student_idx ON fee_payments (student_id, receipt_date DESC);
CREATE INDEX IF NOT EXISTS fee_payments_daybook_idx ON fee_payments (branch_id, receipt_date)
    WHERE status = 'posted';

-- ─── allocation ──────────────────────────────────────────────────────────────
--
-- Which invoices a payment settled, and by how much. A separate table rather
-- than a column on the payment because one payment routinely clears two terms,
-- and "₹15,000 against Term 1 and Term 2" is a different fact from "₹15,000".
--
-- The unallocated remainder of a payment is an advance — money held, not earned
-- — and is posted to 2000 Fee in Advance rather than left implicit.
CREATE TABLE IF NOT EXISTS fee_payment_allocations (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    payment_id uuid NOT NULL REFERENCES fee_payments(id) ON DELETE RESTRICT,
    invoice_id uuid NOT NULL REFERENCES fee_invoices(id) ON DELETE RESTRICT,
    amount     numeric(14,2) NOT NULL CHECK (amount > 0),
    created_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT fee_alloc_uniq UNIQUE (payment_id, invoice_id)
);

CREATE INDEX IF NOT EXISTS fee_alloc_invoice_idx ON fee_payment_allocations (invoice_id);
CREATE INDEX IF NOT EXISTS fee_alloc_payment_idx ON fee_payment_allocations (payment_id);

-- An invoice cannot be paid more than it is for.
--
-- In the database rather than in Go, on the same reasoning as the ledger's
-- balance check: application code can be bypassed by a script, a migration or a
-- psql session at 11pm, and an over-paid invoice is a refund conversation with a
-- parent. DEFERRABLE because a payment inserts its allocations one row at a
-- time and only the finished set has to be consistent.
--
-- Cancelled payments do not count: cancelling a receipt frees the invoice to be
-- paid again, which is the point.
CREATE OR REPLACE FUNCTION fee_alloc_not_over() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    v_invoice uuid;
    v_net     numeric(14,2);
    v_paid    numeric(14,2);
BEGIN
    v_invoice := COALESCE(NEW.invoice_id, OLD.invoice_id);

    SELECT net INTO v_net FROM fee_invoices WHERE id = v_invoice;
    IF v_net IS NULL THEN
        RETURN NULL;   -- invoice gone; the FK will have complained already
    END IF;

    SELECT COALESCE(SUM(a.amount), 0) INTO v_paid
      FROM fee_payment_allocations a
      JOIN fee_payments p ON p.id = a.payment_id
     WHERE a.invoice_id = v_invoice
       AND p.status = 'posted';

    IF v_paid > v_net THEN
        RAISE EXCEPTION 'invoice % would be over-paid: allocated %, invoice is for %',
            v_invoice, v_paid, v_net
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS fee_alloc_not_over_trg ON fee_payment_allocations;
CREATE CONSTRAINT TRIGGER fee_alloc_not_over_trg
    AFTER INSERT OR UPDATE ON fee_payment_allocations
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION fee_alloc_not_over();

-- ─── append-only ─────────────────────────────────────────────────────────────
--
-- A receipt that has been handed to a parent cannot be made to have never
-- existed. Corrections go through cancellation, which posts a reversal and
-- leaves both rows in place — the same rule ledger_entries enforces, applied to
-- the documents that reference it.
--
-- UPDATE is allowed: it is how a payment is marked cancelled. What is refused is
-- disappearance.
CREATE OR REPLACE FUNCTION fee_no_delete() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION
        '% is append-only: cancel the record instead of deleting it, so the correction stays on the audit trail',
        TG_TABLE_NAME
        USING ERRCODE = 'restrict_violation';
END $$;

DROP TRIGGER IF EXISTS fee_payments_no_delete ON fee_payments;
CREATE TRIGGER fee_payments_no_delete
    BEFORE DELETE ON fee_payments
    FOR EACH ROW EXECUTE FUNCTION fee_no_delete();

DROP TRIGGER IF EXISTS fee_invoices_no_delete ON fee_invoices;
CREATE TRIGGER fee_invoices_no_delete
    BEFORE DELETE ON fee_invoices
    FOR EACH ROW EXECUTE FUNCTION fee_no_delete();

DROP TRIGGER IF EXISTS fee_alloc_no_delete ON fee_payment_allocations;
CREATE TRIGGER fee_alloc_no_delete
    BEFORE DELETE ON fee_payment_allocations
    FOR EACH ROW EXECUTE FUNCTION fee_no_delete();

-- TRUNCATE bypasses BEFORE DELETE entirely — found the hard way while cleaning
-- up ledger test rows in stage 2, where DELETE was refused and TRUNCATE quietly
-- succeeded. A statement-level trigger is the only thing that catches it.
CREATE OR REPLACE FUNCTION fee_no_truncate() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION '% cannot be truncated: it is the school''s financial record',
        TG_TABLE_NAME
        USING ERRCODE = 'restrict_violation';
END $$;

DROP TRIGGER IF EXISTS fee_payments_no_truncate ON fee_payments;
CREATE TRIGGER fee_payments_no_truncate
    BEFORE TRUNCATE ON fee_payments
    FOR EACH STATEMENT EXECUTE FUNCTION fee_no_truncate();

DROP TRIGGER IF EXISTS fee_invoices_no_truncate ON fee_invoices;
CREATE TRIGGER fee_invoices_no_truncate
    BEFORE TRUNCATE ON fee_invoices
    FOR EACH STATEMENT EXECUTE FUNCTION fee_no_truncate();

DROP TRIGGER IF EXISTS fee_alloc_no_truncate ON fee_payment_allocations;
CREATE TRIGGER fee_alloc_no_truncate
    BEFORE TRUNCATE ON fee_payment_allocations
    FOR EACH STATEMENT EXECUTE FUNCTION fee_no_truncate();

-- ─── the dues view ───────────────────────────────────────────────────────────
--
-- Outstanding per invoice, with paid derived from the allocations rather than
-- carried as a column. A denormalised `paid` would be one more thing that can
-- drift from the allocations that justify it, and the dues register is exactly
-- where a drift would be believed.
CREATE OR REPLACE VIEW fee_invoice_balances AS
SELECT i.id                AS invoice_id,
       i.branch_id,
       i.student_id,
       i.session_id,
       i.assignment_id,
       i.enrollment_id,
       i.term_id,
       i.term_name,
       i.term_sequence,
       i.issue_date,
       i.due_date,
       i.gross,
       i.concession,
       i.net,
       i.status,
       COALESCE(paid.amount, 0)          AS paid,
       i.net - COALESCE(paid.amount, 0)  AS outstanding
  FROM fee_invoices i
  LEFT JOIN LATERAL (
       SELECT SUM(a.amount) AS amount
         FROM fee_payment_allocations a
         JOIN fee_payments p ON p.id = a.payment_id
        WHERE a.invoice_id = i.id
          AND p.status = 'posted'
  ) paid ON true;
