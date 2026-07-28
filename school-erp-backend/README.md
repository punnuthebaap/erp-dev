# school-erp-backend

Go / Gin modular monolith. Multi-school SaaS: **schema per school**, `branch_id` sub-division inside it.

## Run it (Stage D)

**Windows (PowerShell)** — no `make` or `openssl` needed:

```powershell
.\make.ps1 setup      # creates .env, generates the RS256 keypair into ./secrets
.\make.ps1 up         # postgres + redis + migrate + api + worker
.\make.ps1 bootstrap  # prompts for the first platform admin
```

**macOS / Linux / Git Bash:**

```bash
make setup
make up
go run ./cmd/bootstrap -email you@example.com -password 'a-long-password' -name 'Platform Admin'
```

**Plain Go, no task runner** (works identically everywhere):

```
go run ./cmd/keygen
go run ./cmd/migrate -target=all
go run ./cmd/bootstrap -email you@example.com -password 'a-long-password'
go run ./cmd/api
```

`cmd/keygen` exists so key generation does not depend on `openssl` being on PATH —
it isn't, on Windows. Keys are refused if they already exist; `-force` replaces
them, which signs out every user.

Smoke test:

```bash
# 1. platform admin logs in
curl -s localhost:8080/api/v1/auth/login \
  -H 'content-type: application/json' \
  -d '{"identifier":"you@example.com","password":"a-long-password"}'

# 2. provision a school — creates schema, runs migrations, seeds 8 roles,
#    creates the primary branch and the school's first super_admin
curl -s localhost:8080/api/v1/schools \
  -H "authorization: Bearer $PLATFORM_TOKEN" -H 'content-type: application/json' \
  -d '{"name":"Delhi Public School Ranchi","slug":"dps-ranchi",
       "branch_name":"Main Campus","branch_code":"MAIN",
       "admin_name":"Principal","admin_email":"principal@dps.example",
       "admin_password":"another-long-password"}'

# 3. that school's admin logs in and sees only their own schema
curl -s localhost:8080/api/v1/branches -H "authorization: Bearer $SCHOOL_TOKEN"
```

## Layout

```
cmd/
  api/        HTTP server
  worker/     asynq consumer (critical / default / low queues)
  migrate/    -target=control|tenants|all — fans out across every school schema
  bootstrap/  creates the first platform admin
internal/
  config/           every Stage D→P→S difference lives here
  httpx/            response envelope, request context, actor
  middleware/       request id, recovery, logging, CORS, auth, tenant tx, RBAC, audit
  modules/
    auth/           login, refresh rotation w/ reuse detection, logout, me
    rbac/           role → permission resolution, Redis-cached
    tenant/         school provisioning, branches, roles
  platform/
    cache/          Redis: token denylist, permission cache, login throttle
    database/       pools, tenant resolver, per-schema migrator, embedded SQL
    storage/        S3 API only (R2 at Stage D, S3 at Stage S)
  router/           the entire middleware chain, declared once
pkg/
  jwtx/ logger/ password/
```

## Route groups

Every future module registers into exactly one of these:

| Group | Chain | Use for |
|---|---|---|
| `public` | — | login, refresh, gateway webhooks |
| `platform` | auth + platform-admin | our own console (school provisioning) |
| `protected` | auth + resolve tenant | reads that need no transaction (`/auth/me`) |
| `tenantScoped` | auth + resolve tenant + **open tx** | everything else |

`tenantScoped` opens one transaction per request pinned to the school's schema and
commits only on 2xx. Repositories take `httpx.Tx(c)`, never a pool — that is what
makes it structurally impossible for one request to touch two schools.

## Non-obvious decisions

- **`QueryExecModeExec`** ([postgres.go](internal/platform/database/postgres.go)) — pgx's statement cache is keyed on SQL text. With `search_path` switching per request, a statement prepared under `school_a` can be reused under `school_b` and still read `school_a`'s tables. Implicit prepare is therefore disabled. Costs one round trip; prevents cross-tenant leakage.
- **Hand-rolled migrator** ([migrator.go](internal/platform/database/migrator.go)) — golang-migrate assumes one target schema with one version pointer. Tenant migrations must fan out across N schemas, each with its own version, under an advisory lock.
- **Refresh reuse detection** — presenting an already-rotated refresh token revokes the entire token family, converting theft into a forced re-login.
- **Audit is async** — a fee collection must not slow down or fail because an audit row could not be written. Drops are logged loudly.
- **Partitioning at row zero** — `control.audit_log` is partitioned by month from migration 1. Retrofitting that onto 200M rows costs a maintenance window.
- **`TenantResolver` indirection** — promoting a school from Pool to Bridge or Silo tier is an `UPDATE control.tenants SET dsn = ...`, not a refactor.

## Status

R0 complete: platform, tenancy, auth, RBAC, audit, storage, worker skeleton.
Compiles clean, `go vet` clean, unit tests cover password hashing and JWT/refresh
semantics. **Not yet exercised against a live Postgres** — no Docker in the build
environment. Run `make up` and the smoke test above before building R1 on top.
