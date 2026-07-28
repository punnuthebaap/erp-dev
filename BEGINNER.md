# Beginner's Guide — School ERP

Read this if you are new to the project. It explains what the system is, how the
pieces fit together, how to run it on your own machine, and how to look at the
data. No prior knowledge of Go, Docker or Postgres is assumed.

**Related docs:** [HANDOFF.md](HANDOFF.md) is the deep technical context (why each
decision was made). This file is the practical "get it running and understand it"
guide.

---

## 1. What is this?

A **School ERP** — one web + mobile application that runs a school's daily
operations: admissions, attendance, fees, exams, timetable, payroll, transport,
library, and communication with parents.

It is **multi-tenant SaaS**: one running system serves many schools at once, and
each school's data is completely walled off from the others.

Three words you will see constantly:

| Term | Meaning here |
|---|---|
| **Tenant** | One school (e.g. "Delhi Public School Ranchi"). Each gets its own private database schema. |
| **Branch** | One campus inside a school (e.g. "Main Campus", "Junior Wing"). A school can have many. |
| **Role** | What a person is allowed to do — Super Admin, Admin, Teacher, Accountant, Student, Parent, Receptionist, Librarian. |

The hierarchy: **School → Branch → Class → Section → Student.**

---

## 2. The big picture

```mermaid
flowchart LR
    B["Browser<br/>Next.js web app<br/>:3000"]
    M["Phone<br/>Expo mobile app"]
    A["Go API — Gin<br/>:8080"]
    P[("PostgreSQL<br/>:5432")]
    R[("Redis<br/>:6379")]
    W["Worker<br/>background jobs"]

    B --> A
    M --> A
    A --> P
    A --> R
    R --> W
    W --> P
```

**Five moving parts.** Four of them run inside Docker; the web app runs directly
on your machine.

| Part | What it is | Why it exists |
|---|---|---|
| **Postgres** | The database | Stores everything: schools, users, branches, roles, audit trail |
| **Redis** | In-memory store | Caches permissions, remembers logged-out tokens, holds the job queue |
| **API** (Go) | The backend | All business logic and security. Nothing else touches the database. |
| **Worker** (Go) | Background jobs | Slow work (sending WhatsApp/SMS, generating PDF reports) so the API stays fast |
| **Web** (Next.js) | The browser UI | What an admin/accountant/teacher sees |

Postgres, Redis, API and Worker are containers. The web app you start yourself
with `npm run web`.

### Why a "modular monolith" and not microservices

The backend is **one program** with strict internal boundaries, not 30 small
services. At our expected size (~180,000 students) one program handles the load
comfortably, and splitting it would mean a fee payment writing to three services
at once — with no way to undo it cleanly if one fails. The internal boundaries
mean any module *can* be split out later if it ever needs to be.

---

## 3. How a school's data is kept separate

This is the single most important idea in the codebase.

Inside one Postgres database there are many **schemas** (think: folders for
tables):

```
erp (the database)
├── control              ← shared: list of schools, all user logins, audit trail
├── school_dps_ranchi    ← everything belonging to DPS Ranchi
│   ├── branches
│   ├── roles
│   └── settings
└── school_st_xavier     ← everything belonging to St Xavier
    ├── branches
    ├── roles
    └── settings
```

**Every school gets its own schema.** School A's tables and School B's tables have
the same names but are entirely separate objects.

**Why this matters:** if a developer ever forgets a `WHERE school_id = ...` in a
query, nothing bad happens — the query physically cannot see another school's
tables. With one shared table for all schools, that same mistake would leak one
school's exam marks to another. For a product holding data on thousands of
children, that difference is existential.

**How it works at runtime:** when you log in, your token says which school you
belong to. On every request the API looks that up and tells Postgres "for this
one request, only look inside `school_dps_ranchi`". The code that reads branches
is completely unaware which school it is serving.

---

## 4. What you need installed

| Tool | Needed for | Check it works |
|---|---|---|
| **Docker Desktop** | Postgres, Redis, API, Worker | `docker --version` |
| **Go 1.26+** | Running backend commands outside Docker | `go version` |
| **Node.js 20+** | The web and mobile apps | `node --version` |
| **Git** | Cloning the code | `git --version` |
| **pgAdmin 4** | Looking at the database visually | Launch it |

### About the Docker sign-in prompt

When Docker Desktop first opens it asks you to sign in with an email and
password. **You can skip it** — click "Continue without signing in". A Docker Hub
account is only needed for *publishing* private images, which this project does
not do. There is no project-provided Docker account; if you ever want one, you
create it yourself at hub.docker.com.

**Docker Desktop must be running** (whale icon in the system tray) before any
`docker` command works. If you see:

```
failed to connect to the docker API ... The system cannot find the file specified
```

that means Docker Desktop is not started. Open it from the Start menu and wait
for the whale icon to stop animating (30–60 seconds).

---

## 5. Getting it running

### 5.1 Clone

```powershell
git clone https://github.com/punnuthebaap/erp-dev.git
cd erp-dev
```

You will see two projects:

```
erp-dev/
├── school-erp-backend/    the Go API
├── school-erp-frontend/   the web + mobile apps
├── HANDOFF.md             deep technical context
└── BEGINNER.md            this file
```

### 5.2 Start the backend

```powershell
cd school-erp-backend
.\make.ps1 setup
```

`setup` does two things:
1. Copies `.env.example` to `.env` — the file holding settings like the database
   address. It is **not** committed to git, because in production it holds real
   passwords.
2. Generates a pair of cryptographic keys in `secrets/`. The API uses the private
   key to *sign* login tokens and the public key to *verify* them, so a token
   cannot be forged. These are also never committed.

> If PowerShell refuses to run the script, run this once:
> `Set-ExecutionPolicy -Scope CurrentUser RemoteSigned`

Now start everything:

```powershell
.\make.ps1 up
```

Wait about 30 seconds, then check:

```powershell
docker compose ps
```

All four services should say `healthy`:

```
SERVICE    STATUS
api        Up (healthy)
postgres   Up (healthy)
redis      Up (healthy)
worker     Up (healthy)
```

Test the API is alive — open <http://localhost:8080/healthz>, you should see `ok`.

### 5.3 Create the first accounts

The system starts completely empty — no users, no schools. Three steps.

**Step 1 — create the platform administrator.** This is *you*, the software
vendor, not a school employee. This account exists to create schools.

```powershell
.\make.ps1 bootstrap
```

It prompts for email, password and name. Use:

| Field | Value |
|---|---|
| email | `admin@erp.local` |
| password | `PlatformAdmin!2026` |
| name | `Platform Admin` |

**Step 2 — create a school.** Log in as the platform admin and call the API. In
PowerShell:

```powershell
$login = Invoke-RestMethod -Uri http://localhost:8080/api/v1/auth/login -Method Post `
  -ContentType 'application/json' `
  -Body '{"identifier":"admin@erp.local","password":"PlatformAdmin!2026"}'
$token = $login.data.access_token

$school = @{
  name = "Delhi Public School Ranchi"; slug = "dps-ranchi"
  branch_name = "Main Campus"; branch_code = "MAIN"
  admin_name = "Principal Sharma"
  admin_email = "principal@dps.example"
  admin_password = "SchoolAdmin!2026"
} | ConvertTo-Json

Invoke-RestMethod -Uri http://localhost:8080/api/v1/schools -Method Post `
  -Headers @{ Authorization = "Bearer $token" } `
  -ContentType 'application/json' -Body $school
```

That one call does a lot: creates the `school_dps_ranchi` schema, creates all its
tables, seeds the 8 standard roles with their default permissions, creates the
"Main Campus" branch, and creates the school's first Super Admin login.

**Step 3 — create demo logins for every other role.**

```powershell
docker compose exec api seed -school dps-ranchi
```

It prints the accounts it created. Now you can sign in as a teacher, accountant,
student, parent, and so on.

### 5.4 Start the web app

In a **second** terminal (leave the backend running):

```powershell
cd erp-dev\school-erp-frontend
npm install
npm run setup
npm run web
```

Open <http://localhost:3000>.

---

## 6. All logins

> ⚠️ **Development only.** These are throwaway passwords in a local database.
> Never use them anywhere real.

### Platform (the software vendor — you)

| Email | Password | Can do |
|---|---|---|
| `admin@erp.local` | `PlatformAdmin!2026` | Create and list schools. **Cannot** see inside any school's data. |

### School: Delhi Public School Ranchi

| Role | Email | Password |
|---|---|---|
| Super Admin | `principal@dps.example` | `SchoolAdmin!2026` |
| Admin | `admin@dps-ranchi.local` | `Demo@Pass2026` |
| Teacher | `teacher@dps-ranchi.local` | `Demo@Pass2026` |
| Accountant | `accountant@dps-ranchi.local` | `Demo@Pass2026` |
| Receptionist | `reception@dps-ranchi.local` | `Demo@Pass2026` |
| Librarian | `librarian@dps-ranchi.local` | `Demo@Pass2026` |
| Student | `student@dps-ranchi.local` | `Demo@Pass2026` |
| Parent | `parent@dps-ranchi.local` | `Demo@Pass2026` |

### Infrastructure

| Service | Where | Username | Password |
|---|---|---|---|
| PostgreSQL | `localhost:`**`55432`**, database `erp` | `erp` | `erp` |
| Redis | `localhost:6379` | *(none)* | *(none)* |
| Docker Hub | — | **not required** | **skip sign-in** |

These come from `docker-compose.yml` and are deliberately trivial — this database
only ever exists on your laptop. Production uses AWS-generated credentials that
no human ever types.

### What each role can currently do

R0 (the current stage) built the foundation: logins, permissions, schools and
branches. The role differences are **real and enforced**, but there are only a
few screens to see them on yet:

| Role | Permissions | Can view branches? | Can create a branch? |
|---|---|---|---|
| Super Admin | 9 | ✅ | ✅ |
| Admin | 7 | ✅ | ❌ 403 |
| Accountant | 2 | ✅ | ❌ 403 |
| Receptionist | 2 | ✅ | ❌ 403 |
| Teacher | 1 | ✅ | ❌ 403 |
| Librarian | 1 | ✅ | ❌ 403 |
| Student / Parent | 1 | ✅ | ❌ 403 |

Sign in as `teacher@dps-ranchi.local` and you will see a smaller sidebar than the
Super Admin — that is the permission system working, not a bug.

**Being honest about scope:** attendance, fees, exams, homework and timetable do
**not exist yet**. They are R1–R6. What exists today is the platform everything
else will be built on.

---

## 7. Looking at the database with pgAdmin 4

### Connect

1. Open pgAdmin 4. It asks for a **master password** the first time — this is
   pgAdmin's own password to protect saved connections. Pick anything you will
   remember; it has nothing to do with our database.
2. Right-click **Servers** → **Register** → **Server…**
3. **General** tab → Name: `School ERP Local`
4. **Connection** tab:

| Field | Value |
|---|---|
| Host name/address | `localhost` |
| Port | **`55432`** ← not 5432 |
| Maintenance database | `erp` |
| Username | `erp` |
| Password | `erp` |
| Save password | ✅ tick it |

5. **Save**.

> ### ⚠️ Why 55432 and not 5432?
>
> The PostgreSQL Windows installer that most people use to get pgAdmin 4 also
> installs a **PostgreSQL server** and starts it automatically on port 5432. That
> server is completely separate from ours and has no `erp` user.
>
> If you point pgAdmin at 5432 you reach *that* server instead of our container,
> and you get:
>
> ```
> FATAL: password authentication failed for user "erp"
> ```
>
> which looks like a wrong password but is really "right password, wrong server".
>
> So our container publishes on **55432** instead. Nothing had to be uninstalled
> or stopped — both servers run happily side by side. Inside Docker the containers
> still talk to each other on 5432; only the host-facing port moved.
>
> To confirm you are on the right server, run this in the Query Tool. It should
> return `erp` / `erp` — the native server would say `postgres` / `postgres`:
> ```sql
> SELECT current_database(), current_user;
> ```
> (Don't check `inet_server_port()` — it reports `5432`, the port *inside* the
> container. The 55432 → 5432 mapping happens outside Postgres, so it cannot see it.)

> If it still cannot connect, the containers are not running. Run
> `docker compose ps` in `school-erp-backend`.

### Where things are

Navigate: **Servers → School ERP Local → Databases → erp → Schemas**

You will see `control`, `public`, and one `school_*` schema per school.

**`control` schema — shared across all schools:**

| Table | Contains |
|---|---|
| `tenants` | One row per school |
| `users` | **Every login in the system**, from every school |
| `refresh_tokens` | Active sessions |
| `permissions` | The catalogue of all possible permissions |
| `audit_log` | Every change anyone made |

**`school_dps_ranchi` schema — only this school:**

| Table | Contains |
|---|---|
| `branches` | This school's campuses |
| `roles` | This school's 8 roles |
| `role_permissions` | What each role is allowed to do |
| `settings` | This school's configuration |

To see a table's contents: right-click it → **View/Edit Data** → **All Rows**.

### 7.1 Optional: create a second school

Isolation is much easier to *see* than to read about. Re-run the Step 2 snippet
from §5.3 with different values:

```powershell
$school2 = @{
  name = "St Xavier School"; slug = "st-xavier"
  branch_name = "Doranda Campus"; branch_code = "DOR"
  admin_name = "Fr Thomas"
  admin_email = "head@stx.example"
  admin_password = "SchoolAdmin!2026"
} | ConvertTo-Json

Invoke-RestMethod -Uri http://localhost:8080/api/v1/schools -Method Post `
  -Headers @{ Authorization = "Bearer $token" } `
  -ContentType 'application/json' -Body $school2
```

Refresh pgAdmin (right-click **Schemas** → **Refresh**) and a second
`school_st_xavier` schema appears, with its own `branches` and its own 8 `roles`.
Log into the web app as `head@stx.example` and `/branches` shows only "Doranda
Campus" — never DPS Ranchi's campuses. That is the isolation from §3, visible.

### Why are logins in `control` and not per school?

Because when someone types their email on the login page, we do not yet know
which school they belong to — that is exactly what we are trying to find out. So
all logins live in one shared table, and each row records which school it belongs
to. Everything *after* login happens inside that school's own schema.

### Useful queries

Open **Tools → Query Tool** and try:

```sql
-- Which schools exist?
SELECT name, slug, schema_name, status FROM control.tenants;

-- Everyone who can log in, and to which school
SELECT u.full_name, u.email, u.role_key, t.name AS school
FROM control.users u
LEFT JOIN control.tenants t ON t.id = u.tenant_id
ORDER BY t.name NULLS FIRST, u.role_key;

-- Branches of one school (note the schema prefix)
SELECT name, code, is_primary FROM school_dps_ranchi.branches;

-- Every school schema, and how many branches each holds.
-- Run this after creating a second school (§7.1) to see isolation directly:
-- identical table names, completely separate rows.
SELECT n.nspname AS schema,
       (xpath('/row/c/text()',
              query_to_xml(format('SELECT count(*) AS c FROM %I.branches', n.nspname),
                           false, true, '')))[1]::text::int AS branches
FROM pg_namespace n
WHERE n.nspname LIKE 'school\_%'
ORDER BY 1;

-- What can a teacher do?
SELECT rp.permission_code, rp.scope
FROM school_dps_ranchi.role_permissions rp
JOIN school_dps_ranchi.roles r ON r.id = rp.role_id
WHERE r.key = 'teacher';

-- Recent activity
SELECT created_at, action, status, ip FROM control.audit_log
ORDER BY created_at DESC LIMIT 20;
```

---

## 8. Running Docker by hand

`.\make.ps1 up` is a shortcut. Here is what it actually runs, and what else you
can do. All commands are run from `school-erp-backend`.

### Everyday

| Command | What it does |
|---|---|
| `docker compose up -d` | Start everything in the background |
| `docker compose up -d --build` | Rebuild the Go images first — **needed after changing Go code** |
| `docker compose ps` | Show what is running and whether it is healthy |
| `docker compose down` | Stop and remove containers. **Data is kept.** |
| `docker compose down -v` | Stop and **delete the database**. Start over from empty. |
| `docker compose restart api` | Restart just the API |

`-d` means "detached" — run in the background and give you your prompt back.

### Reading logs

```powershell
docker compose logs api            # everything the API has printed
docker compose logs -f api         # follow live (Ctrl+C to stop)
docker compose logs --tail 50 api  # last 50 lines
docker compose logs                # all services at once
```

The API prints one JSON line per request:

```json
{"level":"INFO","msg":"request","method":"GET","path":"/api/v1/branches",
 "status":200,"duration_ms":6,"user_id":"d84e...","role":"super_admin","tenant":"dps-ranchi"}
```

That single line tells you who did what, to which school, and how long it took.

### Running commands inside a container

```powershell
docker compose exec api seed -school dps-ranchi   # create demo logins
docker compose exec api migrate -target=all       # apply database migrations
docker compose exec postgres psql -U erp -d erp   # Postgres command line
docker compose exec redis redis-cli               # Redis command line
```

`exec` means "run this inside the already-running container".

### Full reset

When the database is in a confusing state, throw it away:

```powershell
docker compose down -v
docker compose up -d --build
.\make.ps1 bootstrap
```

Then re-create the school and re-run the seeder (§5.3). This is safe and takes
about a minute — nothing here is precious.

### Running without Docker

The API can run directly on your machine, which is faster for development because
you skip the image rebuild:

```powershell
docker compose up -d postgres redis   # keep only the databases in Docker
go run .\cmd\api                      # run the API from source
```

---

## 9. How the application works, screen by screen

### The login screen — `/login`

You type an email (or phone) and password.

1. The browser sends them to the **Next.js server**, not directly to Go. This
   middle step exists for one reason: security.
2. Next.js forwards them to the Go API, which checks the password.
3. Go returns **two tokens**:
   - an **access token**, valid 15 minutes — sent with every request to prove who
     you are
   - a **refresh token**, valid 30 days — used only to get a new access token
4. Next.js keeps the refresh token in an **httpOnly cookie** — a cookie that
   JavaScript is not allowed to read. The access token is held in the page's
   memory only.

**Why the split?** If an attacker ever injects a script into the page, they can
read memory (getting 15 minutes of access) but they *cannot* read an httpOnly
cookie (which would have given them 30 days). Neither is stored in
`localStorage`, which any script can read and which survives closing the tab.

**Try it:** enter a wrong password. Then try an email that does not exist. You get
the identical message, "Incorrect username or password", and both take the same
amount of time. That is deliberate: a faster "no such user" response would let an
attacker discover which emails are registered.

### After login — the shell

The left sidebar is **built from your permissions**, not from your role name. The
API sends back a list like `{"tenant.read":"school","role.read":"school"}` and the
UI shows only the matching menu items.

**Why not just check the role?** Because schools are allowed to edit their own
roles — a school might create a "Vice Principal" role, or remove fee access from
Accountants. Code that said `if (role === 'accountant')` would break the moment a
school customises anything.

**Try it:** log in as Super Admin, note the sidebar. Log out, log in as
`teacher@dps-ranchi.local` — fewer items. Same code, different permissions.

### `/dashboard`

Currently shows your school, your role, and how many permissions you hold. It is a
placeholder: real widgets (today's fee collection, attendance %, pending
approvals) arrive with R2 and R3, once there is data to show.

### `/branches`

This is the one complete feature, and it is the template every future module
follows.

- **Viewing** the list needs the `tenant.read` permission
- The **"Add branch"** button only appears if you have `tenant.manage`
- Creating one immediately refreshes the list

**Try it:** log in as `admin@dps-ranchi.local`. You can see branches, but there is
no "Add branch" button — Admin has `tenant.read` but not `tenant.manage`. If you
sent the create request manually anyway, the API would reject it with **403
Forbidden**. The hidden button is a convenience; **the server is the actual
security boundary.** Never trust the UI to enforce permissions.

### Logging out

Two things happen. The refresh cookie is deleted, and the API adds your access
token to a **denylist** in Redis until it would have expired anyway. Without the
denylist, that token would keep working for up to 15 more minutes.

---

## 10. What happens on one request

Follow `GET /api/v1/branches` from click to screen:

```mermaid
flowchart TD
    A["Browser sends the request<br/>with its access token"] --> B["Is the token real?<br/>verified with the public key"]
    B -- no --> X["401 Unauthorized"]
    B --> C["Was it logged out?<br/>check Redis denylist"]
    C -- yes --> X
    C --> D["Which school?<br/>read it from the token"]
    D --> E["Load that role's permissions<br/>from Redis, or Postgres if not cached"]
    E --> F["Does the role have tenant.read?"]
    F -- no --> Y["403 Forbidden"]
    F --> G["Open a database transaction<br/>locked to school_dps_ranchi"]
    G --> H["Run the query — it can only<br/>see this school's tables"]
    H --> I["2xx? commit. Error? undo everything."]
    I --> J["JSON response"]
```

Two details worth understanding:

**One transaction per request.** If a request half-succeeds — say it creates a
branch and then fails while saving settings — everything is undone. You never end
up with half-written data.

**The schema lock is set per request**, not per connection. Database connections
are shared and reused between requests, so the lock is scoped to the transaction
and disappears the moment it ends. This is why one request can never accidentally
read another school's data.

---

## 11. Where the code lives

### Backend — `school-erp-backend/`

```
cmd/                    programs you can run
  api/                  the web server
  worker/               background jobs
  migrate/              creates/updates database tables
  bootstrap/            creates the first platform admin
  seed/                 creates demo logins
  keygen/               generates the login-signing keys
internal/
  config/               reads settings from .env
  middleware/           runs before every request: auth, permissions, logging
  modules/              one folder per feature
    auth/               login, logout, tokens
    rbac/               permission lookups
    tenant/             schools, branches, roles
  platform/
    database/           Postgres connections + the .sql migration files
    cache/              Redis
    storage/            file uploads
  router/               the list of all URLs
```

Each module has the same four files, and they form a chain:

| File | Job | Rule |
|---|---|---|
| `handler.go` | Read the HTTP request, return the response | Never talks to the database |
| `service.go` | The business rules | Never touches HTTP |
| `repository.go` | The SQL | Nothing else writes SQL |
| `model.go` | The data shapes | — |

`handler → service → repository`, never backwards. Once you have read one module
you can find your way around all of them.

### Frontend — `school-erp-frontend/`

```
apps/web/               the browser app (Next.js)
  src/app/              one folder = one URL
    login/              → /login
    (app)/dashboard/    → /dashboard
    (app)/branches/     → /branches
    api/auth/           the secure middle layer for login
  src/lib/              session handling, API calls, menu config
  src/components/       reusable UI pieces
apps/mobile/            the phone app (Expo)
packages/types/         data shapes shared by web and mobile
packages/api-client/    the code that calls the API — used by both apps
```

**Why `packages/`?** The web app and phone app talk to the same API. Writing that
code twice guarantees the two drift apart. Shared packages mean one change updates
both.

---

## 12. Common problems

| Symptom | Cause | Fix |
|---|---|---|
| `docker: command not found` | Docker Desktop not installed or not on PATH | Install it, then restart the terminal |
| `cannot find the file specified` on any docker command | Docker Desktop not started | Open it, wait for the whale to settle |
| `'make' is not recognized` | `make` is a Unix tool | Use `.\make.ps1` instead |
| `'cp' is not recognized` | Same reason | `.\make.ps1 setup` (backend), `npm run setup` (frontend) |
| pgAdmin: `FATAL: password authentication failed for user "erp"` | You are connected to the **native** PostgreSQL on 5432, not our container | Use port **55432** (§7) |
| pgAdmin cannot connect at all | Containers not running | `docker compose ps` |
| Web app shows "Unable to reach the server" | Backend not running | Check <http://localhost:8080/healthz> |
| Go code change has no effect | The container runs the **old** image | `docker compose up -d --build` |
| A new school gets fewer tables than an existing one | You rebuilt only *one* service, so `api` and `migrate` are running different builds. Both embed the migration files. | `docker compose up -d --build` with **no service name** — it rebuilds everything |
| Login says "Incorrect username or password" but you are sure | 5 failed attempts locks the account 15 minutes | Wait, or clear `locked_until` in `control.users` |
| Port 5432 already in use | Another Postgres is installed | Stop it, or change the port in `docker-compose.yml` |
| PowerShell "cannot be loaded because running scripts is disabled" | Script execution policy | `Set-ExecutionPolicy -Scope CurrentUser RemoteSigned` |

---

## 13. What to read next

1. **Run everything** in §5 until you can log in as three different roles and see
   the sidebar change.
2. **Open pgAdmin** and run the isolation query in §7 — seeing two schools with
   identically-named, separately-populated tables is the fastest way to
   understand the design.
3. **Read one module end to end**: `internal/modules/tenant/` — handler, then
   service, then repository. It is ~300 lines and every other module copies its
   shape.
4. **Follow one request** in the browser DevTools Network tab while clicking
   around, and match it to the log line in `docker compose logs -f api`.
5. **Then read [HANDOFF.md](HANDOFF.md)** for the reasoning behind each decision
   and the full roadmap.

### Vocabulary

| Term | Plain meaning |
|---|---|
| **API** | The backend program; the UI asks it for everything |
| **Endpoint** | One URL the API answers, e.g. `GET /api/v1/branches` |
| **Migration** | A `.sql` file that creates or changes tables, applied in order |
| **Schema** | A folder of tables inside a database |
| **Token** | A signed pass proving who you are |
| **Middleware** | Code that runs before every request (auth, logging, permissions) |
| **RBAC** | Role-Based Access Control — who is allowed to do what |
| **Container** | A packaged program that runs the same on every machine |
| **Transaction** | A group of database changes that all succeed or all get undone |
