-- R3 stage 2: the double-entry ledger.
--
-- This table is the reason the seven "financial modules" in the inventory are
-- seven modules and not seven schemas. Fee Collection, Online Payment, Income,
-- Expense, Payroll, Money Map and Passbook are all *views over this one table*.
-- Money Map is the aggregation query; Passbook is the chronological one. Build
-- them as separate tables and you get exactly what the incumbents have: reports
-- that do not reconcile, and no way to prove which one is lying.
--
-- Everything here is enforced in the database rather than in Go. Application
-- code can be bypassed by a migration, a fix-up script, a future module, or a
-- person with psql at 2am during a fee deadline. A ledger that only balances
-- when the Go layer is involved does not balance.

-- ─── chart of accounts ───────────────────────────────────────────────────────
--
-- School-wide, not per branch. "Fee Income" is one account; which branch earned
-- it is a property of the posting, not of the account. Making accounts
-- per-branch would mean a chain with six campuses has six "Fee Income" accounts
-- and no way to ask what the trust earned without knowing all six.
CREATE TABLE IF NOT EXISTS ledger_accounts (
    id        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code      text NOT NULL,
    name      text NOT NULL,

    -- The five account classes. Everything else in accounting is a report over
    -- these, so they are a CHECK and not a lookup table.
    type      text NOT NULL CHECK (type IN ('asset', 'liability', 'income', 'expense', 'equity')),

    -- Which side increases this account. Derivable from type, and stored anyway:
    -- it is what turns a raw debit/credit into "+₹500" or "−₹500" on a statement,
    -- and re-deriving it in four places is how the signs end up inconsistent.
    normal_balance text NOT NULL CHECK (normal_balance IN ('debit', 'credit')),

    parent_id uuid REFERENCES ledger_accounts(id) ON DELETE RESTRICT,

    -- System accounts are created by migration and referenced by code from Go.
    -- A school may rename them but must not delete them, or posting breaks.
    is_system boolean NOT NULL DEFAULT false,
    is_active boolean NOT NULL DEFAULT true,

    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT ledger_accounts_code_uniq UNIQUE (code),

    -- An asset or expense account that normally carries a credit balance is
    -- almost always a data-entry error, and it silently inverts every report the
    -- account appears in.
    CONSTRAINT ledger_accounts_normal_side CHECK (
        (type IN ('asset', 'expense')    AND normal_balance = 'debit') OR
        (type IN ('liability', 'income', 'equity') AND normal_balance = 'credit')
    )
);

-- ─── transactions (the header) ───────────────────────────────────────────────
--
-- A header exists so "balanced" is a property of something nameable. Without it
-- the balance rule has nothing to attach to and becomes "the whole table sums to
-- zero", which is true of a ledger with two unrelated broken postings in it.
CREATE TABLE IF NOT EXISTS ledger_transactions (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    branch_id  uuid NOT NULL REFERENCES branches(id) ON DELETE RESTRICT,

    -- The accounting date, which is not the same as created_at. A receipt
    -- entered on Monday for a payment taken on Saturday belongs to Saturday.
    entry_date date NOT NULL DEFAULT current_date,

    -- What caused this posting: 'fee_invoice', 'fee_payment', 'expense',
    -- 'payroll', 'opening_balance', 'reversal'. Deliberately not a CHECK — R6
    -- adds more, and a migration to add an enum value is a bad reason to be
    -- unable to post payroll.
    ref_type   text NOT NULL,
    ref_id     uuid,

    narration  text NOT NULL,

    -- Corrections are reversing entries, never edits. This points at the
    -- transaction being reversed and is what makes a correction auditable
    -- instead of indistinguishable from the original being wrong.
    reverses_id uuid REFERENCES ledger_transactions(id) ON DELETE RESTRICT,

    -- control.users id. No FK: control may be in another database entirely.
    created_by uuid,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS ledger_tx_branch_date_idx ON ledger_transactions (branch_id, entry_date);
CREATE INDEX IF NOT EXISTS ledger_tx_ref_idx         ON ledger_transactions (ref_type, ref_id);
-- A transaction may be reversed exactly once. Reversing a reversal twice is how
-- a "correction" silently doubles the original amount back on.
CREATE UNIQUE INDEX IF NOT EXISTS ledger_tx_reverses_uniq
    ON ledger_transactions (reverses_id) WHERE reverses_id IS NOT NULL;

-- ─── entries (the lines) ─────────────────────────────────────────────────────
--
-- Amounts are numeric(14,2). Never float, never double precision: 0.1 + 0.2 is
-- not 0.3 in binary floating point, and a fee ledger that is off by a paisa is
-- a ledger the school stops trusting. numeric is exact decimal arithmetic.
--
-- 14 digits is ₹999,999,999,999.99 — absurd for one posting, which is the point;
-- the constraint exists to catch a misplaced decimal, not to permit the value.
CREATE TABLE IF NOT EXISTS ledger_entries (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    transaction_id uuid NOT NULL REFERENCES ledger_transactions(id) ON DELETE RESTRICT,
    account_id     uuid NOT NULL REFERENCES ledger_accounts(id) ON DELETE RESTRICT,

    -- Denormalised from the header so the hot queries — a branch's passbook, an
    -- account's balance over a date range — do not join. Kept honest by a
    -- trigger below rather than by whoever writes the INSERT.
    branch_id      uuid NOT NULL REFERENCES branches(id) ON DELETE RESTRICT,
    entry_date     date NOT NULL,

    debit          numeric(14,2) NOT NULL DEFAULT 0,
    credit         numeric(14,2) NOT NULL DEFAULT 0,

    -- Who this line is about, when that is a person. Null for a bank charge.
    student_id     uuid REFERENCES students(id) ON DELETE RESTRICT,

    narration      text,
    created_at     timestamptz NOT NULL DEFAULT now(),

    -- Negative amounts are not a way to express the other side. Allowing them
    -- means the same posting can be written four ways and no report can trust
    -- SUM(debit) to mean what it says.
    CONSTRAINT ledger_entries_non_negative CHECK (debit >= 0 AND credit >= 0),

    -- Exactly one side per line. A line with both is ambiguous; a line with
    -- neither is noise that still has to be read by every aggregate.
    CONSTRAINT ledger_entries_one_side CHECK (
        (debit > 0 AND credit = 0) OR (credit > 0 AND debit = 0)
    )
);

CREATE INDEX IF NOT EXISTS ledger_entries_tx_idx      ON ledger_entries (transaction_id);
CREATE INDEX IF NOT EXISTS ledger_entries_account_idx ON ledger_entries (account_id, entry_date);
CREATE INDEX IF NOT EXISTS ledger_entries_branch_idx  ON ledger_entries (branch_id, entry_date);
CREATE INDEX IF NOT EXISTS ledger_entries_student_idx ON ledger_entries (student_id, entry_date)
    WHERE student_id IS NOT NULL;

-- ─── invariant 1: every transaction balances ─────────────────────────────────
--
-- A CONSTRAINT TRIGGER, DEFERRABLE INITIALLY DEFERRED, so it fires at COMMIT
-- rather than after each INSERT. It has to: the lines of a balanced transaction
-- are inserted one at a time, and after the first one the transaction is
-- necessarily unbalanced. Checking per statement would make posting impossible.
--
-- This is the single most important line of SQL in the financial modules. It is
-- what makes "the books balance" a fact about the database rather than a claim
-- about the Go code.
CREATE OR REPLACE FUNCTION ledger_assert_balanced() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    tx_id   uuid;
    d       numeric(14,2);
    c       numeric(14,2);
    n       int;
BEGIN
    tx_id := COALESCE(NEW.transaction_id, OLD.transaction_id);

    SELECT COALESCE(SUM(debit), 0), COALESCE(SUM(credit), 0), COUNT(*)
      INTO d, c, n
      FROM ledger_entries WHERE transaction_id = tx_id;

    -- A transaction whose lines were all removed is gone, not unbalanced.
    IF n = 0 THEN
        RETURN NULL;
    END IF;

    -- Double entry means at least two lines. One line that happens to sum to
    -- zero is impossible under the one-side CHECK, but a single line could still
    -- appear if that CHECK were ever relaxed.
    IF n < 2 THEN
        RAISE EXCEPTION 'ledger transaction % has % line(s); double entry needs at least 2', tx_id, n
            USING ERRCODE = 'check_violation';
    END IF;

    IF d <> c THEN
        RAISE EXCEPTION 'ledger transaction % does not balance: debits %, credits %', tx_id, d, c
            USING ERRCODE = 'check_violation';
    END IF;

    RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS ledger_entries_balanced ON ledger_entries;
CREATE CONSTRAINT TRIGGER ledger_entries_balanced
    AFTER INSERT OR UPDATE OR DELETE ON ledger_entries
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION ledger_assert_balanced();

-- ─── invariant 2: the ledger is append-only ──────────────────────────────────
--
-- No UPDATE, no DELETE, ever. A correction is a reversing transaction, which
-- leaves both the mistake and the fix visible. This is the difference between an
-- accounting record and a spreadsheet: not that mistakes do not happen, but that
-- they cannot be made to disappear.
--
-- It also protects the one thing nobody notices going wrong — a receipt the
-- parent already has a printout of, quietly edited months later.
CREATE OR REPLACE FUNCTION ledger_append_only() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION
        'ledger_entries is append-only: post a reversing transaction instead of % ing row %',
        lower(TG_OP), OLD.id
        USING ERRCODE = 'restrict_violation';
END $$;

DROP TRIGGER IF EXISTS ledger_entries_no_mutation ON ledger_entries;
CREATE TRIGGER ledger_entries_no_mutation
    BEFORE UPDATE OR DELETE ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION ledger_append_only();

-- TRUNCATE is not a DELETE and does not fire the row-level trigger above. Found
-- exactly the way you would hope — by trying to clean up test rows and being
-- unable to, then reaching for TRUNCATE and watching it work.
--
-- A statement-level TRUNCATE trigger closes it. Revoking the privilege would be
-- the other half of the answer, but that is a grants question and this is the
-- part that travels with the schema.
CREATE OR REPLACE FUNCTION ledger_no_truncate() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'the ledger cannot be truncated'
        USING ERRCODE = 'restrict_violation';
END $$;

DROP TRIGGER IF EXISTS ledger_entries_no_truncate ON ledger_entries;
CREATE TRIGGER ledger_entries_no_truncate
    BEFORE TRUNCATE ON ledger_entries
    FOR EACH STATEMENT EXECUTE FUNCTION ledger_no_truncate();

DROP TRIGGER IF EXISTS ledger_tx_no_truncate ON ledger_transactions;
CREATE TRIGGER ledger_tx_no_truncate
    BEFORE TRUNCATE ON ledger_transactions
    FOR EACH STATEMENT EXECUTE FUNCTION ledger_no_truncate();

-- ─── invariant 3: a line cannot drift from its header ────────────────────────
--
-- branch_id and entry_date are denormalised onto the line for query speed. This
-- fills them from the header rather than trusting the INSERT, so the copy cannot
-- disagree with the original — which would put a payment in the wrong branch's
-- Money Map while the transaction itself looked correct.
CREATE OR REPLACE FUNCTION ledger_entry_inherit() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    h record;
BEGIN
    SELECT branch_id, entry_date INTO h
      FROM ledger_transactions WHERE id = NEW.transaction_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'ledger transaction % does not exist', NEW.transaction_id
            USING ERRCODE = 'foreign_key_violation';
    END IF;

    NEW.branch_id  := h.branch_id;
    NEW.entry_date := h.entry_date;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS ledger_entries_inherit ON ledger_entries;
CREATE TRIGGER ledger_entries_inherit
    BEFORE INSERT ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION ledger_entry_inherit();

-- ─── seed: the minimum chart of accounts ─────────────────────────────────────
--
-- Codes follow the usual 1=asset, 2=liability, 3=equity, 4=income, 5=expense
-- convention, so an accountant recognises the shape immediately. Go references
-- these by code, which is why they are is_system.
INSERT INTO ledger_accounts (code, name, type, normal_balance, is_system) VALUES
    ('1000', 'Cash',                     'asset',     'debit',  true),
    ('1010', 'Bank',                     'asset',     'debit',  true),
    -- What families owe. Every invoice debits this; every payment credits it.
    -- Its balance *is* the school's outstanding fee position.
    ('1100', 'Fee Receivable',           'asset',     'debit',  true),

    -- Money taken before the invoice exists. A liability, not income: the school
    -- owes the family a term of schooling, and booking it as income is how a
    -- school reports a profit it has not earned yet.
    ('2000', 'Fee Received in Advance',  'liability', 'credit', true),
    ('2100', 'Security Deposit',         'liability', 'credit', true),

    ('3000', 'Opening Balance Equity',   'equity',    'credit', true),

    ('4000', 'Fee Income',               'income',    'credit', true),
    ('4900', 'Other Income',             'income',    'credit', true),

    -- Concessions and waivers are an expense, not a smaller invoice. Netting
    -- them off the invoice hides what the school gave away, which is exactly the
    -- number a principal wants at the end of the year.
    ('5000', 'Fee Concession',           'expense',   'debit',  true),
    ('5100', 'Bank Charges',             'expense',   'debit',  true),
    ('5900', 'Other Expenses',           'expense',   'debit',  true)
ON CONFLICT (code) DO NOTHING;
