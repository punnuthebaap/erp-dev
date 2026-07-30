-- R3 stage 1b: give admitted students, their guardians and new staff an actual
-- login.
--
-- Until now `cmd/seed` was the only thing in the entire codebase that ever set
-- students.user_id, guardians.user_id or staff.user_id. A real school could
-- import 800 students and get 800 student rows, 1,200 guardian rows and zero
-- logins — and every parent-facing screen (the inbox, "my children", and every
-- fee screen R3 is about to add) resolves through those columns.
--
-- ─── why this is a queue and not just an INSERT in the admission handler ─────
--
-- Because the login does not live in this database.
--
-- control.users is in the control schema, reached through the control pool. The
-- admission request runs inside a transaction pinned to *this* school's schema,
-- on a different connection — and for a Bridge or Silo tier school, on a
-- different Postgres instance entirely, where `control` is not reachable at all.
-- There is no transaction that can span both.
--
-- So the two writes cannot be atomic, and the interesting question is what
-- happens when the second one fails. Writing control.users first and admitting
-- second orphans a login when admission rolls back. Admitting first and writing
-- the login second — with nothing recording that intent — loses the login
-- silently, which is exactly the failure this whole stage exists to fix.
--
-- Recording the intent in the same transaction as the admission makes the
-- failure recoverable instead: the row commits with the student, and the worker
-- converges. It is the same shape as the R2 notification outbox, for the same
-- reason.
CREATE TABLE IF NOT EXISTS login_provisioning (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),

    subject_type text NOT NULL CHECK (subject_type IN ('student', 'guardian', 'staff')),
    subject_id   uuid NOT NULL,
    branch_id    uuid NOT NULL REFERENCES branches(id) ON DELETE CASCADE,

    -- pending     — queued, not yet attempted (or attempted and retryable)
    -- provisioned — control.users row exists and subject.user_id points at it
    -- skipped     — cannot be provisioned and never will be without an edit,
    --               e.g. a guardian with neither phone nor email
    -- conflict    — the identifier is already a different person's login at this
    --               school; a human has to decide, so it is not retried
    status       text NOT NULL DEFAULT 'pending'
                 CHECK (status IN ('pending', 'provisioned', 'skipped', 'conflict')),
    reason       text,

    -- No FK: control.users may be in another database entirely. The column is a
    -- record of what was created, not a referential guarantee.
    user_id      uuid,

    attempts     int  NOT NULL DEFAULT 0,
    last_error   text,

    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),

    -- The idempotency key. Re-running the backfill, retrying a job and a
    -- double-submitted admission all collapse onto one row per subject.
    CONSTRAINT login_provisioning_subject_uniq UNIQUE (subject_type, subject_id)
);

-- The worker's claim query: pending rows, oldest first. Partial, because
-- provisioned rows are the overwhelming majority within a week of go-live and
-- none of them are ever scanned again.
CREATE INDEX IF NOT EXISTS login_provisioning_pending_idx
    ON login_provisioning (created_at)
    WHERE status = 'pending';

-- "Which parents still have no login?" is an ops question that gets asked, and
-- answering it should not mean a sequential scan of the whole table.
CREATE INDEX IF NOT EXISTS login_provisioning_status_idx
    ON login_provisioning (status, subject_type);
