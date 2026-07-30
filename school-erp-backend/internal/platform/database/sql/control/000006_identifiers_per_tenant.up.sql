-- R3: scope login identifiers to a school instead of the whole platform.
--
-- The old indexes were globally unique, which made a real and ordinary case
-- unrepresentable: a parent with one child at St. Xavier's and another at Delhi
-- Public School cannot have the same phone number on both records. Until now
-- that did not bite, because the only rows in control.users were created by
-- cmd/bootstrap, cmd/seed and school provisioning — a handful per school. R3
-- starts provisioning a login for every guardian at admission, so the first
-- sibling pair across two schools would have hit a unique-violation on an
-- INSERT nobody could see or fix.
--
-- Going per-tenant now is one index swap. Doing it after a few thousand parent
-- logins exist is a live data migration across every school schema.
--
-- The alternative considered and rejected was a global identity plus a
-- user_tenants join table and a school-picker screen. It gives a parent one
-- password everywhere, but it makes users.tenant_id a join rather than a
-- column, which is the thing the JWT, the refresh-token family and the Redis
-- RBAC cache key are all built on. One user row still belongs to exactly one
-- school; that invariant is what makes a request's tenant unambiguous.

DROP INDEX IF EXISTS control.users_email_uniq;
DROP INDEX IF EXISTS control.users_phone_uniq;

-- NULLS NOT DISTINCT is load-bearing, not decoration.
--
-- Platform admins (us) have tenant_id IS NULL. Postgres' default treats every
-- NULL as distinct from every other NULL, so a plain unique index on
-- (tenant_id, email) would happily accept two platform admins with the same
-- address — the one account class where a duplicate is most dangerous.
-- NULLS NOT DISTINCT makes those NULLs collide, which is what we want.
--
-- Requires PG15+. The stack runs 17.
CREATE UNIQUE INDEX IF NOT EXISTS users_tenant_email_uniq
    ON control.users (tenant_id, email) NULLS NOT DISTINCT
    WHERE email IS NOT NULL AND status <> 'deleted';

CREATE UNIQUE INDEX IF NOT EXISTS users_tenant_phone_uniq
    ON control.users (tenant_id, phone) NULLS NOT DISTINCT
    WHERE phone IS NOT NULL AND status <> 'deleted';

-- Login resolves an identifier before it knows the school, so both lookups are
-- unanchored by definition. Without these, every login is two sequential scans
-- of a table that grows with total students across all schools.
CREATE INDEX IF NOT EXISTS users_email_lookup_idx
    ON control.users (email) WHERE email IS NOT NULL AND status <> 'deleted';

CREATE INDEX IF NOT EXISTS users_phone_lookup_idx
    ON control.users (phone) WHERE phone IS NOT NULL AND status <> 'deleted';
