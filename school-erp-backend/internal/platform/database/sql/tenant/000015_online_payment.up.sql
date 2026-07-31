-- R3 stage 5: taking fees online.
--
-- Stage 4 recorded money handed over a counter. This records money that arrives
-- while nobody is watching — which changes two things and nothing else:
--
--   1. **Nobody is authenticated.** A gateway posts to a URL it was configured
--      with months ago and carries no token. The school is named in that URL and
--      the request is proved by an HMAC against that school's own secret.
--
--   2. **The same event arrives more than once.** Every payment gateway retries
--      on a slow response, and several deliver at-least-once by design. "Credit
--      this payment" must therefore be safe to run repeatedly — which is what
--      fee_payments.idempotency_key, added in stage 4, is for.
--
-- Settlement itself is *not* re-implemented here. A webhook ends by calling the
-- same fees.Collect that the counter uses, so an online receipt is numbered,
-- allocated, posted and cancellable exactly like any other. A second collection
-- path would be a second set of rules to keep in step, and they would drift.

-- ─── gateway configuration ───────────────────────────────────────────────────
--
-- Per branch, like every other piece of configuration here, because a chain's
-- campuses routinely settle into different bank accounts and therefore hold
-- different merchant accounts.
--
-- provider is text with no CHECK: adding Cashfree or PayU should be a Go file
-- and a row, never a migration that locks the table. The Go side keeps a
-- registry of what it can actually verify and refuses politely if a school names
-- one this build does not implement — a clear error beats a constraint that has
-- to be shipped before a school can even try.
CREATE TABLE IF NOT EXISTS payment_gateways (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider   text NOT NULL,
    display_name text NOT NULL DEFAULT '',

    -- Null = the school-wide account, used by any branch without its own.
    branch_id  uuid REFERENCES branches(id) ON DELETE CASCADE,

    -- Merchant credentials. key_id is public (it goes to the browser);
    -- key_secret and webhook_secret are not, and are never returned by any read
    -- endpoint — the repository does not even select them into the model.
    key_id         text NOT NULL DEFAULT '',
    key_secret     text NOT NULL DEFAULT '',
    webhook_secret text NOT NULL DEFAULT '',

    -- Which payment_modes row an online receipt is booked under, so online money
    -- lands in the account the school chose rather than one hard-coded here.
    payment_mode_id uuid REFERENCES payment_modes(id) ON DELETE RESTRICT,

    -- Anything provider-specific a school needs to set without a schema change.
    config     jsonb NOT NULL DEFAULT '{}'::jsonb,

    is_test    boolean NOT NULL DEFAULT true,
    is_active  boolean NOT NULL DEFAULT false,

    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT payment_gateways_uniq UNIQUE NULLS NOT DISTINCT (provider, branch_id)
);

-- At most one active gateway per branch, and one school-wide. Two would make
-- "which one does the pay button use" an ordering accident.
CREATE UNIQUE INDEX IF NOT EXISTS payment_gateways_one_active
    ON payment_gateways (branch_id) NULLS NOT DISTINCT
    WHERE is_active;

-- ─── payment orders ──────────────────────────────────────────────────────────
--
-- What a parent intends to pay, recorded *before* they are sent to the gateway.
--
-- Written first on purpose. If the order only existed at the gateway, a webhook
-- for a payment we had never heard of would be unattributable — and that is
-- exactly the message that arrives at 2am. With the row already present, an
-- unknown order is a fact worth alerting on rather than a guess to be made.
CREATE TABLE IF NOT EXISTS payment_orders (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),

    branch_id  uuid NOT NULL REFERENCES branches(id) ON DELETE RESTRICT,
    student_id uuid NOT NULL REFERENCES students(id) ON DELETE RESTRICT,
    session_id uuid NOT NULL REFERENCES academic_sessions(id) ON DELETE RESTRICT,

    gateway_id uuid REFERENCES payment_gateways(id) ON DELETE RESTRICT,
    provider   text NOT NULL,

    -- The gateway's own id for this order. Null until the provider assigns one;
    -- unique when present, so a webhook can be matched on it.
    provider_order_id text,

    amount     numeric(14,2) NOT NULL CHECK (amount > 0),

    -- What the parent chose to pay, if they chose. Kept as the request shape
    -- rather than as rows, because until the money arrives this is an intention,
    -- not an allocation — and an allocation table implying settled money is
    -- exactly the confusion worth avoiding.
    allocations jsonb NOT NULL DEFAULT '[]'::jsonb,

    status     text NOT NULL DEFAULT 'created'
               CHECK (status IN ('created', 'paid', 'failed', 'expired', 'cancelled')),
    failure_reason text,

    -- Set once settled. This is the join from "someone paid" to the receipt.
    payment_id uuid REFERENCES fee_payments(id) ON DELETE RESTRICT,

    created_by uuid,          -- control.users; the parent, or a clerk on their behalf
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    paid_at    timestamptz
);

CREATE UNIQUE INDEX IF NOT EXISTS payment_orders_provider_uniq
    ON payment_orders (provider, provider_order_id)
    WHERE provider_order_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS payment_orders_student_idx ON payment_orders (student_id, created_at DESC);
CREATE INDEX IF NOT EXISTS payment_orders_open_idx    ON payment_orders (created_at)
    WHERE status = 'created';

-- ─── the webhook log ─────────────────────────────────────────────────────────
--
-- Every delivery, including the ones that were rejected.
--
-- Rejected deliveries are the point. A payment a school insists was made, and a
-- signature that started failing after a key rotation, are both answered here and
-- nowhere else. A webhook handler that logs only what it accepted cannot explain
-- the money it silently dropped.
CREATE TABLE IF NOT EXISTS payment_webhook_events (
    id       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider text NOT NULL,

    -- The gateway's own event id. This is the idempotency key of the *delivery*,
    -- as distinct from the idempotency of the payment: a gateway may send two
    -- different events about one payment, and the same event twice.
    event_id text NOT NULL,
    event_type text NOT NULL DEFAULT '',

    order_id uuid REFERENCES payment_orders(id) ON DELETE SET NULL,

    signature_ok boolean NOT NULL DEFAULT false,
    payload  jsonb NOT NULL,

    status   text NOT NULL DEFAULT 'received'
             CHECK (status IN ('received', 'processed', 'duplicate', 'ignored', 'rejected', 'failed')),
    error    text,

    received_at  timestamptz NOT NULL DEFAULT now(),
    processed_at timestamptz,

    -- The whole idempotency guarantee, in one line. A redelivered event collides
    -- here and is answered 200 without being credited twice. In the database
    -- rather than in Go because two webhook deliveries can land on two API
    -- replicas at the same instant, and no amount of application-side checking
    -- resolves that race.
    CONSTRAINT payment_webhook_events_uniq UNIQUE (provider, event_id)
);

CREATE INDEX IF NOT EXISTS payment_webhook_events_recent_idx
    ON payment_webhook_events (received_at DESC);
-- The two questions actually asked of this table: what failed, and what have we
-- not managed to process.
CREATE INDEX IF NOT EXISTS payment_webhook_events_problem_idx
    ON payment_webhook_events (status, received_at DESC)
    WHERE status IN ('failed', 'rejected');

-- Webhook events are evidence: keep them, like receipts.
DROP TRIGGER IF EXISTS payment_webhook_events_no_delete ON payment_webhook_events;
CREATE TRIGGER payment_webhook_events_no_delete
    BEFORE DELETE ON payment_webhook_events
    FOR EACH ROW EXECUTE FUNCTION fee_no_delete();

DROP TRIGGER IF EXISTS payment_webhook_events_no_truncate ON payment_webhook_events;
CREATE TRIGGER payment_webhook_events_no_truncate
    BEFORE TRUNCATE ON payment_webhook_events
    FOR EACH STATEMENT EXECUTE FUNCTION fee_no_truncate();

-- ─── seed: the online payment mode already exists ────────────────────────────
--
-- payment_modes seeded ONLINE in 000013 and the collection screen already hides
-- is_online modes, because a counter clerk cannot take money a gateway settles.
-- Nothing to add here: an online receipt is booked under that row, which means a
-- school can point online money at a different bank account simply by editing it.
