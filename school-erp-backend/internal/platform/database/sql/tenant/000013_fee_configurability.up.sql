-- R3 stage 3b: make the money side configurable per school AND per branch.
--
-- The rule this migration exists to enforce: a school changing how it charges,
-- what it calls things, how it numbers receipts, or which payment methods it
-- accepts must never require a code change or a migration. Every one of those is
-- a row a school edits.
--
-- ─── 1. settings could not be per branch at all ───────────────────────────────
--
-- `settings` was declared with `key` as the sole PRIMARY KEY while also carrying
-- a branch_id. Two branches could therefore never hold the same setting: the
-- second INSERT collided with the first, and a chain's campuses were silently
-- forced onto one shared value. Every per-branch preference from here on — fee
-- policy, receipt numbering, payment methods — depends on this being fixed
-- before any of them are written.
--
-- NULL branch_id keeps its meaning: the school-wide default. NULLS NOT DISTINCT
-- so there is exactly one school-wide row per key, for the same reason it was
-- needed on control.users.
ALTER TABLE settings DROP CONSTRAINT IF EXISTS settings_pkey;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'settings_key_branch_uniq'
    ) THEN
        ALTER TABLE settings
            ADD CONSTRAINT settings_key_branch_uniq UNIQUE NULLS NOT DISTINCT (key, branch_id);
    END IF;
END $$;

-- A surrogate key, since (key, branch_id) is now the natural one and rows need
-- something stable to be addressed by.
ALTER TABLE settings ADD COLUMN IF NOT EXISTS id uuid NOT NULL DEFAULT gen_random_uuid();

CREATE INDEX IF NOT EXISTS settings_branch_idx ON settings (branch_id);

-- ─── 2. payment modes are data, not a CHECK constraint ───────────────────────
--
-- How a school takes money differs by school and changes over time: one accepts
-- cash and cheque only, another adds UPI this year and drops DD next. Modelling
-- this as an enum or a CHECK would mean a migration every time — and a migration
-- is not something a school can do for itself.
--
-- Each mode also carries the ledger account it lands in, which is what lets a
-- school add "Paytm QR — Branch 2" pointing at its own bank account without
-- anyone touching Go.
CREATE TABLE IF NOT EXISTS payment_modes (
    id        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code      text NOT NULL,
    name      text NOT NULL,

    -- Null = available at every branch. Set = that branch only, so one campus
    -- can accept a payment method the others do not.
    branch_id uuid REFERENCES branches(id) ON DELETE CASCADE,

    -- Where the money lands. Cash goes to 1000, everything else usually to 1010,
    -- but a school with a separate account per campus points them wherever it
    -- likes. A code rather than an FK, matching how the ledger is addressed
    -- everywhere else.
    account_code text NOT NULL DEFAULT '1000',

    -- Cheque and NEFT need a number recorded; cash does not. Driving this from
    -- data means the collection form asks for a reference exactly when the
    -- school says it should.
    requires_reference boolean NOT NULL DEFAULT false,

    -- Online modes are settled by a gateway webhook rather than by a person at a
    -- counter, so the collection screen hides them.
    is_online boolean NOT NULL DEFAULT false,

    is_active  boolean NOT NULL DEFAULT true,
    sort_order int     NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT payment_modes_code_branch_uniq UNIQUE NULLS NOT DISTINCT (code, branch_id)
);

CREATE INDEX IF NOT EXISTS payment_modes_active_idx ON payment_modes (branch_id, sort_order)
    WHERE is_active;

-- Sensible defaults, all school-wide (branch_id NULL) and all editable. A school
-- that never takes cheques deactivates that row; it does not ask us to.
INSERT INTO payment_modes (code, name, account_code, requires_reference, is_online, sort_order) VALUES
    ('CASH',       'Cash',           '1000', false, false, 10),
    ('UPI',        'UPI',            '1010', true,  false, 20),
    ('CARD',       'Card',           '1010', true,  false, 30),
    ('CHEQUE',     'Cheque',         '1010', true,  false, 40),
    ('NEFT',       'NEFT / IMPS',    '1010', true,  false, 50),
    ('DD',         'Demand Draft',   '1010', true,  false, 60),
    ('ONLINE',     'Online payment', '1010', true,  true,  70)
ON CONFLICT (code, branch_id) DO NOTHING;

-- ─── 3. fee policy per branch ────────────────────────────────────────────────
--
-- Receipt numbering and late-fee rules are the two things every school wants
-- shaped its own way, and the two most annoying to hard-code. A chain's campuses
-- routinely number receipts separately — "DPS/RNC/26-27/00042" — because their
-- books are audited separately.
CREATE TABLE IF NOT EXISTS fee_settings (
    branch_id uuid PRIMARY KEY REFERENCES branches(id) ON DELETE CASCADE,

    -- Receipt numbers. Tokens are substituted at issue time:
    --   {PREFIX} {SESSION} {BRANCH} {SEQ}
    -- so a school can have 'RCP/{SESSION}/{SEQ}' or '{BRANCH}-{SEQ}' or just
    -- '{SEQ}', without any of those being a special case in code.
    receipt_prefix   text NOT NULL DEFAULT 'RCP',
    receipt_format   text NOT NULL DEFAULT '{PREFIX}/{SESSION}/{SEQ}',
    receipt_seq_pad  int  NOT NULL DEFAULT 5 CHECK (receipt_seq_pad BETWEEN 1 AND 12),
    -- Per branch and reset per session, which is what "receipt no. 1" means to a
    -- school in April.
    receipt_next_seq bigint NOT NULL DEFAULT 1 CHECK (receipt_next_seq > 0),

    -- Late fees. 'none' | 'flat' | 'per_day' | 'percent'. Text with a CHECK
    -- rather than an enum type so adding a mode later is an ALTER, not a type
    -- rebuild that locks the table.
    late_fee_mode    text NOT NULL DEFAULT 'none'
                     CHECK (late_fee_mode IN ('none', 'flat', 'per_day', 'percent')),
    late_fee_value   numeric(14,2) NOT NULL DEFAULT 0 CHECK (late_fee_value >= 0),
    -- Stops a per-day charge quietly exceeding the fee itself over a long summer.
    late_fee_cap     numeric(14,2) CHECK (late_fee_cap IS NULL OR late_fee_cap >= 0),

    -- Whether a parent may pay less than the full instalment. Schools differ
    -- sharply on this and both answers are legitimate.
    allow_part_payment boolean NOT NULL DEFAULT true,
    -- Whether a term can be paid before the earlier one is cleared. Off by
    -- default: paying Term 3 while Term 1 is outstanding makes a dues report
    -- meaningless.
    allow_out_of_order boolean NOT NULL DEFAULT false,

    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Give every existing branch a default row so no screen has to handle "not
-- configured yet" as a special case.
INSERT INTO fee_settings (branch_id)
SELECT id FROM branches
ON CONFLICT (branch_id) DO NOTHING;

-- ─── 4. custom ledger accounts ───────────────────────────────────────────────
--
-- ledger_accounts was already a table, so a school could always have its own
-- chart. What was missing is the guard: is_system marks the accounts Go posts to
-- by code, and those must not be deleted or have their type changed, or posting
-- breaks in a way nobody will connect to the edit that caused it. Renaming is
-- fine and expected.
CREATE OR REPLACE FUNCTION ledger_protect_system_accounts() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        IF OLD.is_system THEN
            RAISE EXCEPTION 'account % is required by the system and cannot be deleted (deactivate it instead)', OLD.code
                USING ERRCODE = 'restrict_violation';
        END IF;
        RETURN OLD;
    END IF;

    IF OLD.is_system AND (NEW.code <> OLD.code OR NEW.type <> OLD.type
                          OR NEW.normal_balance <> OLD.normal_balance) THEN
        RAISE EXCEPTION 'account % is required by the system: its name may be changed, its code and type may not', OLD.code
            USING ERRCODE = 'restrict_violation';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS ledger_accounts_protect_system ON ledger_accounts;
CREATE TRIGGER ledger_accounts_protect_system
    BEFORE UPDATE OR DELETE ON ledger_accounts
    FOR EACH ROW EXECUTE FUNCTION ledger_protect_system_accounts();

-- An account that has ever been posted to must not be deleted either, whether it
-- is a system account or one the school added: the entries referencing it are
-- immutable, so deleting the account would orphan a row nobody can explain.
-- The FK on ledger_entries.account_id already enforces this (ON DELETE RESTRICT);
-- the trigger above covers the system accounts that have no entries yet.
