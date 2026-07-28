-- Control schema: platform-level identity, tenant registry, audit.
-- Everything here is cross-tenant by design. Domain data never lives here.

-- WITH SCHEMA public is mandatory, not stylistic.
--
-- The migrator runs every migration under `SET LOCAL search_path TO <schema>, public`,
-- and CREATE EXTENSION without a SCHEMA clause installs into the FIRST schema on
-- that path — i.e. `control`. The types would then be invisible to anything running
-- under a different search_path: every tenant schema, and any query that does not
-- schema-qualify (`bootstrap` hit exactly this: `type "citext" does not exist`).
--
-- Extensions are database-wide objects and belong in public, which is on every
-- search_path by default.
CREATE EXTENSION IF NOT EXISTS pgcrypto WITH SCHEMA public;
CREATE EXTENSION IF NOT EXISTS citext   WITH SCHEMA public;

-- If a database was created before this fix, relocate them. No-op otherwise.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace
                WHERE e.extname = 'citext' AND n.nspname <> 'public') THEN
        ALTER EXTENSION citext SET SCHEMA public;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace
                WHERE e.extname = 'pgcrypto' AND n.nspname <> 'public') THEN
        ALTER EXTENSION pgcrypto SET SCHEMA public;
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS tenants (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name         text        NOT NULL,
    slug         text        NOT NULL UNIQUE,
    schema_name  text        NOT NULL UNIQUE,
    -- NULL = Pool tier (primary cluster). A DSN here promotes the school to
    -- Bridge/Silo tier without any application change.
    dsn          text,
    tier         text        NOT NULL DEFAULT 'pool'
                 CHECK (tier IN ('pool', 'bridge', 'silo')),
    status       text        NOT NULL DEFAULT 'active'
                 CHECK (status IN ('provisioning', 'active', 'suspended', 'deleted')),
    contact_email text,
    contact_phone text,
    settings     jsonb       NOT NULL DEFAULT '{}'::jsonb,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

-- Static catalogue of every permission the application recognises.
-- Roles are per-tenant and editable; the catalogue is not.
CREATE TABLE IF NOT EXISTS permissions (
    code        text PRIMARY KEY,          -- e.g. 'fees.collect'
    module      text NOT NULL,             -- e.g. 'fees'
    action      text NOT NULL,             -- e.g. 'collect'
    description text NOT NULL
);

CREATE TABLE IF NOT EXISTS users (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- NULL tenant_id = platform super admin (us), not a school user.
    tenant_id         uuid REFERENCES tenants(id) ON DELETE CASCADE,
    -- NULL branch_id = school-wide scope (trust/management users).
    branch_id         uuid,
    role_id           uuid,                -- FK lives in the tenant schema; validated in app
    role_key          text        NOT NULL,
    email             citext,
    phone             text,
    password_hash     text        NOT NULL,
    full_name         text        NOT NULL,
    status            text        NOT NULL DEFAULT 'active'
                      CHECK (status IN ('active', 'invited', 'suspended', 'deleted')),
    must_change_password boolean  NOT NULL DEFAULT false,
    failed_attempts   int         NOT NULL DEFAULT 0,
    locked_until      timestamptz,
    last_login_at     timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);

-- TODO(R2): a parent with children in two schools needs one email across tenants.
-- Until multi-tenant login selection ships, identifiers are globally unique.
CREATE UNIQUE INDEX IF NOT EXISTS users_email_uniq ON users (email) WHERE email IS NOT NULL AND status <> 'deleted';
CREATE UNIQUE INDEX IF NOT EXISTS users_phone_uniq ON users (phone) WHERE phone IS NOT NULL AND status <> 'deleted';
CREATE INDEX IF NOT EXISTS users_tenant_idx ON users (tenant_id, branch_id) WHERE status = 'active';

-- Rotating refresh tokens with reuse detection. A replayed token revokes the
-- entire family, which is what turns token theft into a forced re-login rather
-- than a silent persistent session.
CREATE TABLE IF NOT EXISTS refresh_tokens (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    family_id    uuid        NOT NULL,
    token_hash   text        NOT NULL UNIQUE,   -- sha256 of the opaque token
    expires_at   timestamptz NOT NULL,
    revoked_at   timestamptz,
    replaced_by  uuid REFERENCES refresh_tokens(id),
    user_agent   text,
    ip           inet,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS refresh_tokens_user_idx   ON refresh_tokens (user_id) WHERE revoked_at IS NULL;
CREATE INDEX IF NOT EXISTS refresh_tokens_family_idx ON refresh_tokens (family_id);

-- Audit log is partitioned from day one. Retrofitting partitioning onto a live
-- 200M-row table costs a maintenance window; doing it at zero rows costs nothing.
CREATE TABLE IF NOT EXISTS audit_log (
    id          uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id   uuid,
    user_id     uuid,
    action      text        NOT NULL,       -- 'auth.login', 'fees.collect', ...
    resource    text,
    resource_id text,
    status      int         NOT NULL,
    ip          inet,
    user_agent  text,
    meta        jsonb       NOT NULL DEFAULT '{}'::jsonb,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (id, created_at)
) PARTITION BY RANGE (created_at);

CREATE TABLE IF NOT EXISTS audit_log_default PARTITION OF audit_log DEFAULT;

CREATE INDEX IF NOT EXISTS audit_log_tenant_idx ON audit_log (tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS audit_log_user_idx   ON audit_log (user_id, created_at DESC);

-- Creates the next N monthly partitions; called by the scheduler each month.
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

        IF NOT EXISTS (SELECT 1 FROM pg_class WHERE relname = part_name) THEN
            EXECUTE format(
                'CREATE TABLE %I PARTITION OF %I FOR VALUES FROM (%L) TO (%L)',
                part_name, p_table, start_date, end_date
            );
        END IF;
    END LOOP;
END $$;

-- Create the partitions immediately, while the DEFAULT partition is still empty.
--
-- This ordering is not optional. Postgres validates a new partition's range
-- against every row already sitting in the DEFAULT partition, so once rows
-- accumulate there, ATTACH fails with "updated partition constraint for default
-- partition would be violated by some row" and the only way forward is to detach,
-- re-route and reattach. Creating partitions up front means that never happens.
SELECT ensure_monthly_partitions('audit_log', 3);
