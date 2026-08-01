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

Role differences are **real and enforced by the server**, and there are now
enough screens to see them clearly:

Every row below was checked against the running API, not assumed:

| Role | Perms | Students | Classes | Staff | Import | Register | Mark | Staff att. | Notices | Publish |
|---|---|---|---|---|---|---|---|---|---|---|
| Super Admin | 33 | view + admit | view + create | view + add | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Admin | 29 | view + admit | view + create | view + add | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Receptionist | 13 | view + admit | view | view | ❌ | ✅ | ❌ | ✅ | read | ❌ |
| Teacher | 10 | view | view | ❌ | ❌ | **own sections** | **own sections** | ❌ | read | ❌ |
| Accountant | 10 | view | ❌ | view | ❌ | report only | ❌ | ✅ | read | ❌ |
| Parent | 8 | **own children** | ❌ | ❌ | ❌ | own child | ❌ | ❌ | addressed | ❌ |
| Student | 7 | **self only** | ❌ | ❌ | ❌ | self | ❌ | ❌ | addressed | ❌ |
| Librarian | 5 | view | ❌ | view | ❌ | ❌ | ❌ | ❌ | read | ❌ |

Sign in as `teacher@dps-ranchi.local` and the sidebar is shorter than the Super
Admin's — that is the permission system working, not a bug.

**Three worth trying, because they show three different mechanisms:**

1. **Parent → Students.** You see only the child that login is a guardian of. Ask
   for another student directly and you get **404, not 403** — a 403 would
   confirm that child exists, which a parent should not learn.
2. **Teacher → Attendance.** The teacher can open and mark IX-A, because the
   seeder made them its class teacher. Create a second section and they get
   `not_your_section` on it — same campus, same role, different answer. That is
   `own` scope resolving through the **timetable**, not through the role.
3. **Accountant → Attendance report.** The report works while the register itself
   returns 403. The accounts office needs the numbers for fee follow-up and has
   no business marking a child present. (This one was broken until R2 closed:
   the permission existed but the route only accepted a different one, so the
   grant reached nothing.)

> **If you see a 404 where you expected data:** check which *branch* the login is
> in. A school can have several campuses, and a user scoped to one gets **404**
> for another's records — deliberately, since 403 would confirm they exist. The
> freshly seeded demo has a single campus, so this should not bite; it did during
> development, and it looks exactly like a broken permission.

**Being honest about scope:** fees, exams, homework and timetable do **not exist
yet** — they are R3–R5. What exists is the platform (R0), the academic core
everything hangs off (R1), and attendance + notices + the notification service
(R2).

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

**`school_dps_ranchi` schema — only this school (29 tables, plus one
`student_attendance_YYYYMM` partition per month):**

| Table | Contains |
|---|---|
| `branches` | This school's campuses |
| `roles` / `role_permissions` | This school's 8 roles and what each may do |
| `academic_sessions` | 2026-27 etc. Exactly one is active |
| `classes` / `sections` | The teaching structure for a session |
| `subjects` / `class_subjects` | Subjects and which class/teacher takes them |
| `staff` | Employees |
| `students` | Student records |
| `student_enrollments` | **Which class and section each student is in, per session** |
| `guardians` | Parents and guardians |
| `student_categories` / `houses` | General/OBC/SC/ST/EWS/RTE, and school houses |
| `departments` / `designations` | Staff organisation |
| `import_jobs` / `import_rows` | Bulk import history and every staged row |
| `student_attendance` | The daily register. **Split into monthly partitions** |
| `staff_attendance` | Employee attendance, check-in/out, worked minutes |
| `holidays` / `attendance_settings` | The working calendar and the weekly off |
| `notices` / `notice_targets` / `notice_reads` | The notice board, who it is for, who opened it |
| `notifications` | **The outbox** — every message before it is sent, and what happened |
| `device_tokens` | Phones registered for push |
| `settings` | This school's configuration |

**Why `student_attendance` looks like eight tables.** Expand it in pgAdmin and
you will see `student_attendance_202607`, `_202608` and so on. It is one table
split by month, because it is by far the biggest thing here: a 5,000-student
school taking attendance every period writes roughly **9 million rows a year**.
Every query asks about a date range, so Postgres can skip every month you did not
ask for. A background job creates the next four months ahead of time — creating
them *after* rows arrive is painful enough that there is already one migration in
this repo that exists only to repair it.

### The one table worth understanding: `student_enrollments`

A student's class and section are **not** columns on `students`. They live in
`student_enrollments`, one row per student per session.

This looks like extra work until you need any of these, all of which are normal:

- A student repeats a year → two enrolments, different classes, both true
- A student moves section in November → the row updates; history stays intact
- "Which section was Aarav in during 2025-26?" → still answerable in 2030

If class/section lived on the student row, promoting everyone in April would
**overwrite** last year's answer, and last year's report cards and attendance
would silently point at the wrong class. Every later module — attendance, fees,
exams — joins through this table for that reason.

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

A row is still tied to exactly **one** school. A parent with children at two
schools has two rows, which is why the same phone number can appear twice in this
table — but never twice for the same school:

```sql
-- The uniqueness rule. Note it is (tenant_id, email), not email alone.
SELECT indexname, indexdef
  FROM pg_indexes
 WHERE schemaname = 'control' AND tablename = 'users'
   AND indexname LIKE '%uniq%';
```

You will see `NULLS NOT DISTINCT` on both indexes. That is there because platform
admins (the software vendor — you) have no school, so their `tenant_id` is NULL.
Postgres normally treats every NULL as different from every other NULL, which
would have quietly allowed two platform admins to share one email address — the
one kind of account where a duplicate would be most dangerous.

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

-- The roster, the way the app assembles it: student + placement + guardian
SELECT s.admission_no, s.first_name, s.last_name,
       c.name AS class, sec.name AS section, e.roll_no,
       g.name AS primary_guardian, g.phone
FROM school_dps_ranchi.students s
JOIN school_dps_ranchi.student_enrollments e ON e.student_id = s.id
JOIN school_dps_ranchi.classes  c   ON c.id   = e.class_id
JOIN school_dps_ranchi.sections sec ON sec.id = e.section_id
LEFT JOIN school_dps_ranchi.guardians g ON g.student_id = s.id AND g.is_primary
WHERE s.status = 'active'
ORDER BY c.level, sec.name, e.roll_no;

-- Every import and what it did
SELECT original_filename, entity, status,
       total_rows, valid_rows, invalid_rows, imported_rows
FROM school_dps_ranchi.import_jobs
ORDER BY created_at DESC;

-- Why did a row fail? (errors are stored per cell)
SELECT row_number, status, errors
FROM school_dps_ranchi.import_rows
WHERE status = 'invalid'
ORDER BY row_number;

-- Recent activity
SELECT created_at, action, status, ip FROM control.audit_log
ORDER BY created_at DESC LIMIT 20;

-- The register, summarised per section and day
SELECT c.name || '-' || sec.name AS section,
       a.attendance_date,
       count(*) FILTER (WHERE a.status = 'present') AS present,
       count(*) FILTER (WHERE a.status = 'absent')  AS absent,
       count(*) AS marked
  FROM school_dps_ranchi.student_attendance a
  JOIN school_dps_ranchi.sections sec ON sec.id = a.section_id
  JOIN school_dps_ranchi.classes c    ON c.id   = sec.class_id
 GROUP BY 1, 2
 ORDER BY 2 DESC, 1;

-- The outbox: what was sent, over which channel, and which channels declined
-- first. This is the table to open when a school says a parent never got a
-- message — the answer is always here.
SELECT n.kind, n.status, n.channel,
       coalesce(n.phone, '(in-app)') AS sent_to,
       left(coalesce(n.last_error, ''), 45) AS why_not_the_first_channel
  FROM school_dps_ranchi.notifications n
 ORDER BY n.created_at DESC
 LIMIT 10;
```

Both of the above were run against a live database before being written here.
Every query in this document is — if one does not work, that is a bug worth
reporting, not a typo to work around.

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

## 8.5 How fees are set up (and why almost nothing is hard-coded)

A guiding rule for this project: **anything a school might want different is a
row in a table, not something written into the program.** If a school has to ask
us to change code, we have failed — schools differ in exactly the ways a
hard-coded list gets wrong.

So the fee system is built from four editable pieces:

| Piece | What it is | Example |
|---|---|---|
| **Fee head** | a thing you charge for | Tuition, Transport, Caution Deposit |
| **Fee term** | when money is due | Term 1 due 10 Apr, Term 2 due 10 Jul |
| **Fee structure** | a named plan: which heads, which terms, how much | "Class IX Regular" |
| **Assignment** | which student is on which plan | Rohan → Class IX Regular |

A class does **not** have "a fee". It has several plans — Regular, RTE, Staff
Ward — and which one a child is on is a decision about that child.

**Concessions** (discounts) are separate rows rather than a smaller number on the
bill. That is deliberate: at the end of the year the owner wants to know what the
school gave away and to whom, and a reduced figure cannot answer that.

Two rules about concessions are worth knowing, because they surprise people:

- A **percentage** applies to every line it touches. 10% off is 10% off each one.
- A **flat amount** applies **once**, spread across the matching lines in
  proportion. ₹1,000 off a three-term bill is ₹1,000 total — not ₹1,000 per term.

The split is exact to the paisa. Try it:

```sql
SET search_path TO school_dps_ranchi, public;
SELECT s.name, h.code, t.name AS term, i.amount
  FROM fee_structure_items i
  JOIN fee_structures s ON s.id = i.structure_id
  JOIN fee_heads h      ON h.id = i.fee_head_id
  JOIN fee_terms t      ON t.id = i.term_id
 ORDER BY t.sequence, h.sort_order;
```

**Publishing freezes a structure.** Once published its amounts cannot be edited,
because invoices have been raised against them and a parent may already be
holding a printed receipt. Changing a published fee means creating a new
structure — the old one stays, so last year's bill still makes sense.

**Copying between branches.** A chain designs the plan at one campus and copies
it to the others, optionally with a percentage bump for the new year. Copying
across *schools* is not possible — not because it is blocked, but because each
school's data lives in its own schema and another school's rows are simply not
visible to the query.

**Other things a school sets for itself**, all rows rather than code:

- **Payment methods** (`payment_modes`) — cash, UPI, cheque, or one you add. Each
  says which account the money lands in and whether a reference number is needed.
  A campus can have its own.
- **Receipt numbers** (`fee_settings`) — a format like `{PREFIX}/{SESSION}/{SEQ}`,
  set per branch, because campuses are audited separately.
- **Late fees, part payment, paying terms out of order** — all per-branch
  switches. Schools genuinely disagree on these and both answers are correct.

```sql
SELECT code, name, account_code, requires_reference FROM payment_modes ORDER BY sort_order;
SELECT receipt_format, late_fee_mode, allow_part_payment FROM fee_settings;
```

---

## 8.6 What happens when money actually moves

Sections 8.5 covered the *plan*. This is the *money*, and the two are kept apart
on purpose: a school edits next year's fee structure in March, and that must not
change what anybody has already been billed.

Three things happen, in order.

**1. An invoice is raised.** Someone in the office picks an instalment and clicks
*Raise invoices* on `/fees/dues`. Every student on a published plan gets one
invoice for that term, with the amounts **frozen** — the head names, the amounts,
even which accounting bucket each head belongs to are copied onto the invoice.
Rename "Tuition Fee" to "Academic Fee" in November and April's bill still says
what it said in April.

Running it twice is safe. The second run reports *skipped*, not a second bill —
the database itself refuses a second live invoice for the same student and term.
There is a **Dry run** button that tells you what would happen and writes nothing.

**2. Money is taken.** `/fees/collect` — find the student, pick a method, type an
amount. The screen builds itself from the school's own settings: the methods come
from your `payment_modes` rows, the reference box appears only for methods you
said need one, and if your school does not allow part payments the screen says so
and the server refuses one.

By default a payment settles the **oldest instalment first**. That is not a
preference — if ₹15,000 could land on Term 3 while Term 1 sat unpaid, "who is
behind on fees" would stop being answerable. You can override it per payment when
a parent asks for something specific.

Pay more than is owed and the extra becomes an **advance** — money the school is
holding, not money it has earned. This matters more than it sounds: a school that
counts March prepayments as this year's income overstates its own results.

**3. It is recorded in the ledger.** Every one of the above writes a
double-entry: two sides that must sum to the same number, checked by the database
before it will accept the transaction.

You can see the whole thing for one student at `/fees/passbook/<id>` — charges,
payments, and the running balance. A negative balance means the school owes
*them*, i.e. it is holding an advance.

That passbook is not assembled from invoices and receipts. It is read straight
out of the ledger. That is the whole reason the ledger exists: the passbook, the
dues register and (later) the money-map report are three windows onto **one**
table, so they cannot disagree with each other.

### Mistakes are corrected, never erased

Try deleting a receipt and the database will stop you — collect one first, since
a guard that fires per row has nothing to fire on when the table is empty:

```sql
SET search_path TO school_dps_ranchi, public;
DELETE FROM fee_payments;
-- ERROR: fee_payments is append-only: cancel the record instead of deleting it,
--        so the correction stays on the audit trail
```

To undo a receipt you **cancel** it. That posts an equal-and-opposite entry, and
both the original and the reversal stay visible forever. A parent is holding a
printout with a number on it; a receipt that quietly vanishes, or a gap in a
numbered sequence, is exactly what an auditor reads as concealment.

The same rule applies to the ledger underneath, and it is enforced by the
database rather than by the program — because program code can be bypassed by a
script, and a school's financial record should not depend on everyone
remembering the rules.

### Receipt numbers

Each **branch** counts its own, because campuses are audited separately. The
format is yours: `RCP/{SESSION}/{SEQ}`, `DPS/RNC/{SESSION}/{SEQ}`, or just
`{SEQ}`. The only requirement is that it contains `{SEQ}` — without it every
receipt would carry the same number.

Two clerks collecting at the same instant cannot get the same number: the counter
is incremented and read in one locked step, so the second clerk waits rather than
duplicating.

```sql
SELECT receipt_no, receipt_date, amount, mode_name, status FROM fee_payments
 ORDER BY created_at DESC LIMIT 10;
```

---

## 8.7 Paying online, and why webhooks are the tricky part

A parent taps *Pay*, lands on a payment page, and money moves. The awkward part
is not the paying — it is being *told* about it.

When the payment succeeds, the parent is on the gateway's website, not ours.
Their phone might die, or they might close the tab. So the gateway also tells our
server directly, by POSTing to a URL the school configured. That message is
called a **webhook**, and two things about it are unlike every other request in
this system.

### Nobody is logged in

Every other request carries a token that says who is asking and which school they
belong to. A webhook carries nothing — it comes from a machine at Razorpay, not
from a person.

So the school is named in the URL itself:

```
POST /api/v1/webhooks/payments/manual/dps-ranchi
                                 ^provider ^school
```

But that name is **not** trusted. Anyone can type a URL. What proves the message
is genuine is a **signature**: the gateway and the school share a secret, the
gateway signs the exact bytes of its message with it, and we recompute the same
signature and compare. Only the real gateway can produce a matching one.

This is why naming another school in the URL achieves nothing — that school has a
different secret, so the signature fails. Verified: a genuinely signed message for
one school, re-sent to another school's URL, was refused and nothing was written.

Two smaller consequences worth knowing:

- The signature covers the **raw bytes**. We check it *before* reading the
  message, because reading first would mean acting on numbers an attacker chose.
- A gateway with no secret set is **refused**, not waved through. A half-finished
  setup would otherwise be an address on the public internet where anyone can
  post fake payments.

### The same message arrives more than once

Gateways retry if our reply is slow, and some send every message at least twice
by design. If each delivery created a receipt, a parent who paid ₹15,000 once
would have three receipts and appear to have paid ₹45,000.

So there are two separate guards, because there are two different kinds of
repeat:

| What repeats | How it is stopped |
|---|---|
| the *same message* sent again | the gateway's event id is unique in our table — the second insert simply fails |
| *two different messages* about the same payment | the payment id is unique on the receipt |

Both are enforced by the database, not by our code checking first. Two copies can
arrive at two servers in the very same instant, and only the database can settle
who wins.

Verified: one payment, three deliveries, **one receipt**.

### Online money is not a special kind of money

Once a webhook is verified, it calls the *same function* the fee counter uses.
The receipt is numbered from the school's own format, settles the oldest
instalment first, posts to the same ledger, and can be cancelled the same way.
The only differences are the payment method on it and that nobody was standing at
a desk.

### Everything is written down, including refusals

`payment_webhook_events` records every delivery — the accepted ones *and* the
rejected ones. This is deliberate. When a parent insists they paid and no receipt
exists, that table is the only place with an answer: the message never arrived,
or it arrived and the signature failed (usually because a key was rotated on one
side only).

You can see it at **Online payment** in the sidebar, or:

```sql
SET search_path TO school_dps_ranchi, public;
SELECT received_at, provider, event_type, signature_ok, status, error
  FROM payment_webhook_events ORDER BY received_at DESC LIMIT 20;
```

### Adding a different gateway

Supporting a new provider is a single Go file — the rest of the system does not
change. This build ships **Razorpay** and **Manual** (for a school using its own
bank's payment link, or for trying the whole flow before merchant credentials
exist). Name one we do not support and the error says so, and lists what we do:

> This build does not support "cashfree". Supported: manual, razorpay


---

## 8.8 What a parent sees, and one bug that hid in plain sight

The same login system serves the principal and a parent. What differs is not the
app — it is **scope**.

Every permission is granted at one of three widths:

| Scope | Means |
|---|---|
| `school` | everything, every branch |
| `branch` | everything at their campus |
| `own` | only their own records — their children, their fees |

A parent and an accountant both hold `fee.read`. The accountant holds it at
`branch`; the parent holds it at `own`. Same permission, completely different
people.

### The bug this caused

The **Fees due** register — who is behind, with guardian phone numbers — checked
that the caller held `fee.read`. A parent holds `fee.read`. So a parent could
open the register and read every other family's outstanding fees.

It was invisible in our demo data because only one family had any dues, so the
one row the parent saw *was* their own child. Nothing looked wrong.

The lesson is the one worth remembering from this whole section: **holding a
permission is not the same as holding it widely enough.** Any screen that lists
*across* students now explicitly refuses `own`-scope accounts, and there are
tests that fail if someone removes that check.

If you are curious, the test file is `internal/httpx/scope_test.go`, and its
first test asserts the trap itself rather than the fix — so the next person who
writes a report sees why the extra check exists.

### The parent's own screens

A parent gets a screen built for their question, not a filtered version of the
office's:

- **Web — Fees** (`/my/fees`): each child, what is outstanding, when it is due,
  recent receipts, a link to the full statement, and a **Pay online** button when
  the school has set up a gateway.
- **Mobile — the Fees tab**: the same, read-only and phone-shaped.

The office's register is a different screen and stays on the web, where the
server refuses it to a parent anyway.

### One thing worth understanding about paying online

When a parent pays, the receipt is **not** created by their browser coming back
from the payment page. It is created when the bank tells our server directly
(§8.7).

That is deliberate. If the receipt depended on the browser returning, a parent
whose phone died on the payment screen would have paid and have no receipt. The
screen says so in as many words, because a parent who does not see an instant
confirmation will otherwise pay twice.

### Why the menus differ

Neither app hard-codes "if the user is a parent, show this". Both build their
navigation from the permission set *and its scope*:

- The web sidebar hides staff-only screens from `own`-scope accounts.
- The mobile tab bar does the same. It used to key on the role's name, which was
  a latent bug — schools can rename and clone roles, so a school that renamed
  "Accountant" to "Fee Clerk" would have produced a login with no tabs at all.

Navigation is not security in either app — the server refuses the request either
way. It is about not putting a door in front of someone that only opens onto an
error.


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

#### Where a parent's login actually comes from

Nobody types a parent into a "create user" screen. When the office admits a
student and fills in the primary guardian's phone number, that guardian gets a
login automatically, with a random one-time password sent to them by SMS. The
first time they sign in they are made to choose their own.

The interesting part is that this **cannot happen in one step**, and the reason
is worth understanding because it shapes a lot of the codebase:

- The student record goes into that school's own schema.
- The login goes into `control.users`, which is a different schema — and for a
  large school on its own database, a different *server*.

Two databases cannot be written in one transaction. So if the login were created
directly during admission and something failed halfway, you would get either a
student with no login and nothing recording that fact, or a login for a student
who was never admitted.

Instead, admission writes a small row that says *"this person should get a
login"* into the same schema, in the same transaction as the student. That part
is safe. A background worker then reads those rows and creates the actual
logins, retrying anything that fails. You can watch the whole queue:

```sql
SET search_path TO school_dps_ranchi, public;
SELECT subject_type, status, reason FROM login_provisioning ORDER BY created_at;
```

`status` tells you what happened:

| status | meaning |
|---|---|
| `provisioned` | login created and linked |
| `skipped` | no phone or email on record — very common for young students |
| `conflict` | that phone/email is already someone else's login at this school |

`skipped` is not a failure. A Class 1 student has no phone of their own, so no
account is created for them — their parent's account is the one that matters.
Nobody had to write an age rule; the missing data says it.

For students admitted before this existed, `backfill` queues them:

```powershell
go run ./cmd/backfill -logins -all -dry-run   # count only, writes nothing
go run ./cmd/backfill -logins -all            # actually queue them
go run ./cmd/enqueue -type identity:tick      # provision now instead of waiting
```

> ⚠️ Provisioning sends every one of those people an SMS with a password. On a
> real school with 3,000 students that is thousands of messages at once. Run it
> when the school is expecting it.

#### "Choose your school" — why it sometimes appears

An email or phone number is unique **within one school**, not across the whole
platform. That is on purpose: a parent with one child at DPS Ranchi and another
at St. Xavier's is an ordinary situation, and the same mobile number has to work
on both records.

Almost always the app can work out which school you mean without asking, because
your password differs between them. Only when the *same* identifier **and** the
*same* password exist at two schools is there genuine ambiguity, and only then
does the sign-in form show a list of schools to pick from.

Two details worth noticing, both deliberate:

- The school list only appears **after your password is correct**. If it appeared
  before, anyone could type a stranger's phone number and learn which schools
  they have children at.
- If you get the password wrong while your identifier is ambiguous, you get the
  ordinary "Incorrect username or password" — no list.

The demo logins below are unaffected: each exists at exactly one school, so you
are never asked to choose.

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

### `/classes` — and why it is also the setup screen

A brand-new school has no **academic session**, and without one it cannot have
classes at all: every class belongs to a (branch, session) pair. So rather than
showing an error next to an unusable table, this screen becomes the one action
that helps — create and activate a session (e.g. "2026-27").

Once a session exists you get a card per class, each listing its sections with
live student counts and the class teacher's name.

**Why sections and not just classes?** Because a student is admitted into a
*section*, and attendance, timetables and report cards are all produced per
section.

### `/students`

The roster, with search (name, admission number or phone), a section filter and
paging — plus the admission form.

Admission does three things in **one transaction**: creates the student, places
them in a class and section for the current session, and records their guardians.
If any part fails, none of it is saved. A child in the database with no class, or
with no contactable adult, is not a state worth keeping.

Two details worth noticing:
- **Class and section are one dropdown.** A section already implies its class, so
  two dropdowns would let you pick a mismatched pair the server would reject.
- **Admission number is optional.** Leave it blank and the server generates the
  next one for that branch.

**Try it:** admit a student, then try to admit another with the same roll number
in the same section — you get a clear 409, not a database error.

### `/staff`

Teachers, accountants, librarians and everyone else the school employs. Searchable
and paged.

A staff record is deliberately **separate from a login**. Schools import their
whole roster on day one and hand out logins later, or never for support staff.

### `/imports` — bulk data loading

The screen that makes onboarding a real school possible. Nobody hand-types 5,000
students.

Four steps: **pick what → download the template → upload → review → commit.**

The review step is not optional. Every upload is created as a *dry run*: the
server reads and checks the file, but writes nothing until you press the import
button. You see how many rows are good, how many have problems, and exactly what
is wrong with each one:

```
row 4: [class]         class "IX" section "C" does not exist — import classes first
row 5: [date_of_birth] "31/02/2010" is not a valid date — use DD/MM/YYYY or YYYY-MM-DD
       [father_phone]  "98765" is not a valid phone number
row 6: [admission_no]  duplicate of row 2 in this file
```

**Import in the order shown on screen**: classes → staff → students. Students
reference their class and section *by name*, so those must already exist.

Other things it handles, because real school spreadsheets are messy:
- `First Name`, `first name` and `first_name` are all the same column
- `12/05/1988` and `1988-05-12` both parse; `31/02/2010` is rejected
- `M` and `F` become male/female; `+91 98765 43210` becomes `9876543210`
- Blank rows at the end of the file are ignored, not reported as errors

**Safe to re-run.** Rows are matched on admission number (or employee code), so
fixing your file and uploading again *updates* the same students rather than
creating duplicates. That is why the default is to refuse a file with any errors —
correcting and retrying costs nothing.

**Try it:** import the same student file twice. The second run reports the rows as
"updated" and the student count does not change.

### `/attendance` — the register

The screen a teacher opens every morning. Pick a section and a date, tap a status
per student, press **Save register**.

Three behaviours are deliberate and worth knowing:

- **Nothing is written until you press Save.** Saving on every tap would look
  more impressive and behave worse: a mistap would already be recorded, and a
  staffroom connection that drops halfway would leave half a register committed.
- **Unmarked students stay unmarked.** The screen says so explicitly — *"3
  students still unmarked — they will be left as they are, not marked absent."*
  "Nobody opened the app" and "the class was absent" are different facts, and
  guessing wrong generates angry phone calls.
- **Marking again corrects the record.** It overwrites in place, so a student can
  never be both present and absent for the same day.

On a Sunday or a declared holiday, a banner appears: *"The school is closed on
this date."* You can still mark a makeup class — it just warns first.

**Try it:** sign in as `teacher@dps-ranchi.local` and open the seeded section —
it works, because the seeder made them its class teacher. Add a second section as
an admin and the same teacher gets *"You can only take attendance for sections
you teach."* That comes from the timetable, not from the role.

A subject assignment counts too: a `class_subjects` row with no section attached
covers **every** section of that class, so a Maths teacher can mark all of IX
without being class teacher of any of it.

### `/attendance/report`

Per-student totals over a date range, with anyone below 75% in red.

The number that matters is **Working days**. It comes from the school calendar —
total days, minus weekly offs, minus declared holidays — *not* from counting the
days someone happened to take the register. Dividing by marked days would quietly
exclude every day nobody bothered, which flatters the school and misleads the
parent.

### `/calendar`

The working week and the holiday list. It looks like a settings page; it is
actually the denominator of every percentage above. Add a holiday and the report
percentages change immediately, because the screen invalidates them on save.

### `/notices` — the notice board

Write a notice, choose who it is for, choose which channels to send over, save it
as a **draft**. Publishing is a separate button behind a confirmation.

Publishing is separate because it is irreversible in the only way that matters:
it pushes to every recipient's phone, and no amount of deleting recalls a message
already delivered. For the same reason a published notice **cannot be edited** —
archive it and post a new one.

Channels are tried **in order** until one reaches each person: WhatsApp, then
SMS, then push, then in-app. A parent without WhatsApp still gets an SMS. A
parent with none of those is recorded as `skipped`, with the reason stored — not
silently dropped.

**Try it:** publish a notice to "All parents" as `admin@dps-ranchi.local`, then
sign in as `parent@dps-ranchi.local`. It is in the list and in the notification
bell. Sign in as `librarian@dps-ranchi.local` and it is not there at all —
librarians were not addressed.

### The notification bell

Top-right of every page. It polls every 60 seconds rather than holding an open
connection, because a live socket per signed-in user is a cost the demo server
does not need to pay for a message that can wait a minute. Real-time arrives with
mobile push, where it actually matters.

### `/branches`

The R0 template every later module follows.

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
| Postgres: `could not open file "base/…": Read-only file system`, or `docker build` fails with `read-only file system` | **The `C:` drive is full.** Docker's VM disk lives on `C:` and goes read-only when it runs out of room. Nothing will build or run until space is freed. | See below |
| Teacher can read a section one day and gets 404 the next | The seeder was re-run. It resets every demo login to the primary campus | Re-run `seed` — it re-aligns the teacher to their staff record's branch |

**When `C:` fills up** — this happened during R2 and cost an hour. Free space
first, *then* restart Docker Desktop; all four caches regenerate on next use:

```powershell
go clean -modcache          # ~1.7 GB
go clean -cache             # ~0.9 GB
npm cache clean --force     # ~0.9 GB
Remove-Item "$env:TEMP\*" -Recurse -Force -ErrorAction SilentlyContinue
```

Then, once Docker is writable again: `docker builder prune -f`.

Permanent fix: move Docker's disk image to another drive in **Docker Desktop →
Settings → Resources → Advanced → Disk image location**.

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
