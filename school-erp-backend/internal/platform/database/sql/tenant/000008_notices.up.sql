-- R2: the notice board and the notification outbox.
--
-- These are one migration because they are one idea. A notice is content; a
-- notification is a delivery attempt. Publishing a notice fans it out into
-- notification rows, and absence alerts write into the same outbox — so there is
-- exactly one place that knows how to reach a parent, one retry policy, and one
-- place to look when a school says "the message never arrived".

-- ─── notices ─────────────────────────────────────────────────────────────────

CREATE TABLE IF NOT EXISTS notices (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    branch_id     uuid        NOT NULL REFERENCES branches(id) ON DELETE CASCADE,
    session_id    uuid        NOT NULL REFERENCES academic_sessions(id) ON DELETE CASCADE,
    title         text        NOT NULL,
    body          text        NOT NULL,
    category      text        NOT NULL DEFAULT 'general'
                  CHECK (category IN ('general', 'holiday', 'exam', 'event', 'fee', 'urgent')),
    attachment_key text,                          -- object-storage key, never a URL
    -- Draft is the default and publishing is a separate, separately-permissioned
    -- action: publishing pushes to every parent's phone and cannot be recalled
    -- from the notifications already sent.
    status        text        NOT NULL DEFAULT 'draft'
                  CHECK (status IN ('draft', 'scheduled', 'published', 'archived')),
    -- Set for 'scheduled'; the dispatcher publishes when it passes.
    publish_at    timestamptz,
    published_at  timestamptz,
    published_by  uuid,                            -- control.users, cross-schema
    expires_on    date,
    is_pinned     boolean     NOT NULL DEFAULT false,
    -- How this notice should reach people, in order of preference. The outbox
    -- falls through the list until one channel accepts it.
    channels      text[]      NOT NULL DEFAULT '{in_app,push}',
    created_by    uuid,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS notices_branch_idx
    ON notices (branch_id, status, published_at DESC);
CREATE INDEX IF NOT EXISTS notices_scheduled_idx
    ON notices (publish_at) WHERE status = 'scheduled';

-- Who a notice is for. Several rows per notice are ORed together, so
-- "all of Class X plus the accounts team" is two rows rather than two notices.
CREATE TABLE IF NOT EXISTS notice_targets (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    notice_id   uuid NOT NULL REFERENCES notices(id) ON DELETE CASCADE,
    target_type text NOT NULL
                CHECK (target_type IN ('all', 'role', 'class', 'section', 'student', 'staff')),
    -- Exactly one of these is set, depending on target_type. Not split into
    -- separate FK columns because the set will grow (house, route, hostel) and
    -- each addition would otherwise be a schema change.
    target_id   uuid,
    role_key    text,
    CONSTRAINT notice_targets_shape_chk CHECK (
        (target_type = 'all'  AND target_id IS NULL AND role_key IS NULL) OR
        (target_type = 'role' AND role_key IS NOT NULL) OR
        (target_type NOT IN ('all', 'role') AND target_id IS NOT NULL)
    )
);

CREATE INDEX IF NOT EXISTS notice_targets_notice_idx ON notice_targets (notice_id);
CREATE INDEX IF NOT EXISTS notice_targets_lookup_idx ON notice_targets (target_type, target_id);

-- Read receipts. A school that sends a fee circular wants to know who has seen
-- it before it starts phoning; this is the table that answers.
CREATE TABLE IF NOT EXISTS notice_reads (
    notice_id uuid        NOT NULL REFERENCES notices(id) ON DELETE CASCADE,
    user_id   uuid        NOT NULL,
    read_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (notice_id, user_id)
);

-- ─── the notification outbox ─────────────────────────────────────────────────
--
-- Every outbound message is a row here before it is a request to any provider.
-- That ordering is the whole design: a crashed worker retries from the table, a
-- provider outage is visible as a status, and "did the parent get it" is a
-- SELECT rather than a support ticket to a WhatsApp vendor.
CREATE TABLE IF NOT EXISTS notifications (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    branch_id     uuid REFERENCES branches(id) ON DELETE CASCADE,
    -- Nullable: an absence alert goes to a guardian's phone number whether or
    -- not that guardian has ever logged in.
    user_id       uuid,
    student_id    uuid REFERENCES students(id) ON DELETE CASCADE,
    phone         text,
    email         citext,
    kind          text        NOT NULL,           -- notice | attendance.absent | fee.due ...
    subject       text,
    body          text        NOT NULL,
    -- Ordered preference; the dispatcher walks it until one channel accepts.
    channels      text[]      NOT NULL DEFAULT '{in_app}',
    -- The channel that actually delivered it. NULL until something does.
    channel       text,
    status        text        NOT NULL DEFAULT 'pending'
                  CHECK (status IN ('pending', 'sent', 'failed', 'skipped', 'read')),
    attempts      smallint    NOT NULL DEFAULT 0,
    last_error    text,
    provider_ref  text,                            -- the vendor's message id
    payload       jsonb       NOT NULL DEFAULT '{}'::jsonb,
    -- Idempotency. Absence alerts are enqueued by a cron that may fire twice and
    -- by a teacher re-marking the register; a parent must not get two identical
    -- messages because of either. Retries reuse the same key and hit this index.
    dedupe_key    text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    sent_at       timestamptz,
    read_at       timestamptz
);

CREATE UNIQUE INDEX IF NOT EXISTS notifications_dedupe_uniq
    ON notifications (dedupe_key) WHERE dedupe_key IS NOT NULL;

-- The dispatcher's only query. Partial, because pending is a vanishing fraction
-- of the table within minutes of a fan-out.
CREATE INDEX IF NOT EXISTS notifications_pending_idx
    ON notifications (created_at) WHERE status = 'pending';

-- The in-app inbox: one user, newest first.
CREATE INDEX IF NOT EXISTS notifications_user_idx
    ON notifications (user_id, created_at DESC) WHERE user_id IS NOT NULL;

-- Push tokens. One user can have several devices; a token that a provider
-- rejects is deleted rather than retried, which is why there is no status here.
CREATE TABLE IF NOT EXISTS device_tokens (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid        NOT NULL,
    token        text        NOT NULL,
    platform     text        NOT NULL CHECK (platform IN ('android', 'ios', 'web')),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT device_tokens_uniq UNIQUE (token)
);

CREATE INDEX IF NOT EXISTS device_tokens_user_idx ON device_tokens (user_id);
