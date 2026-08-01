# School ERP — Project Handoff & Development Context

**Status:** R0, R1 and R2 complete (both repos). **R3 in progress** — stages 0
and 1a landed, see §11.3.
**Last updated:** 30 July 2026
**Repos:** `school-erp-backend/` (Go) · `school-erp-frontend/` (Turborepo)

---

## 0. How to use this document

This is a complete context dump. If you are an AI assistant picking up this
project, read sections 1–9 for *why* every decision was made, section 10 for
*what already exists*, and section 13 for *what to do next*. Do not re-litigate
decisions in sections 4–6 — they were made deliberately with the reasoning
recorded. If you believe one is wrong, say so explicitly with the reason rather
than silently changing it.

The developer is a software engineer with 5+ years of experience in Angular,
React, Node.js and Go (microservices/APIs). Communicate peer-to-peer: no
beginner explanations, no restating established context, tables and diagrams over
prose, decide rather than list options.

---

## 1. What we are building

A multi-tenant School ERP SaaS for the Indian K-12 market, built to compete with
and beat an existing product ("Data Secure School ERP", Ranchi — 30+ modules,
brochure analysed in section 2).

**Customer shape (this drives every sizing decision):**

| | |
|---|---|
| Buyer | Private schools and school trusts in India, tier-1 to tier-3 cities |
| Students per school | **3,000 minimum, typically 5,000–10,000** |
| Structure | School → multiple branches/campuses → classes → sections |
| Launch target | ~5 schools / ~25,000 students |
| Growth target | ~30 schools / ~180,000 students |
| Users per 5k-student school | ~5k students + ~6k parents + ~350 staff ≈ 11k accounts |

**This is not a small-school product.** An earlier draft of this plan assumed
"a few hundred students" and sized infrastructure accordingly; that was corrected.
Every number in section 6 reflects the real scale above.

**8 user roles** (from the incumbent's model, retained): Super Admin, Admin,
Teacher, Accountant, Student, Parent, Receptionist, Librarian. Plus a 9th
internal role, Platform Admin (us), which provisions schools.

---

## 2. Competitive position

### 2.1 The incumbent's module set

36 modules across: multi-branch, e-records, student management, fee collection,
attendance, timetable, session/batch, SMS, examination, income, expense,
academics, HR, homework, library, inventory, transport, hostel, certificates,
front CMS, 15 fixed reports, online examination, system settings, four separate
mobile apps (parent/student/teacher/admin), payroll, teacher leave, Money Map
(interconnected finance), Passbook, Social Post, WhatsApp AI Bot, AI Support Bot,
chat, video class, online fee payment.

Full inventory with sub-sections is in the Phase 1 table (reproduce from the
brochure if needed — all 36 are covered by the flowcharts in section 8).

### 2.2 Benchmarked against

Teachmint, Fedena, Entab CampusCare, MyClassboard, ERPNext Education, PowerSchool.

### 2.3 Gap analysis — where the opportunity is

| Area | Incumbent | Market | Verdict |
|---|---|---|---|
| Core SIS, fees, attendance, exams, HR | ✅ | All ✅ | **Parity — table stakes, no moat.** Must build, must not compete on. |
| **APAAR ID / UDISE+ / DigiLocker** | ❌ | Thin, mostly CSV export | **Biggest wedge.** APAAR is *mandatory* for Class 9/11 registration and Class 10/12 boards from 2026. Hard deadline = purchase trigger. |
| **NEP 2020 Holistic Progress Card** | ❌ | Emerging | **Structural gap.** Needs a rubric engine, not a report template. Incumbents' marks→grade→total schemas cannot be retrofitted quickly. |
| LMS / content / live class | ⚠️ thin | Teachmint dominant (funded, digital-board hardware) | **Do not chase head-on.** |
| AI for teachers | ❌ | Teachmint EduAI (hardware-tied); Indian mid-market ~zero | Open. |
| AI ops (dropout/defaulter prediction) | ❌ | PowerSchool only, enterprise price | **Open field.** Data already in our DB. |
| WhatsApp | ✅ read-only AI bot | Notifications only | **Their one genuine edge.** Must beat with two-way transactional. |
| SMS as a *module* | ✅ | Universal but declining | **Outdated.** Collapse into one Notification service with channel fallback. |
| Reporting | ⚠️ 15 hardcoded reports | ERPNext/PowerSchool have builders | **Structural weakness to exploit.** Build one engine serving UI + WhatsApp bot + scheduled digests. |
| Transport | ⚠️ static routes/vehicles | GPS usually a disconnected third party | Gap: live tracking natively linked to the student roster. |
| Admissions | ⚠️ enquiry table | Some funnel CRM | Gap: no attribution, no follow-up automation. |
| Mobile | 4 separate apps | All ✅ | 4 apps = 4× release + support surface. **We ship one role-aware app.** |

**Strategy in one line:** win on admin + finance + compliance rigour, AI
operational intelligence, and safety — not on content/LMS.

---

## 3. Scale and load assumptions

School ERPs are **spiky, not sustained**. Three peaks drive sizing:

1. **08:00–08:40 attendance** — every teacher submits at once
2. **Result publication** — every parent opens the app within ~30 minutes
3. **Fee due date**

At 5 schools / 25k students, result day ≈ 60k parents, ~50% within 10 minutes
≈ **250–400 rps** with heavy read amplification. Gin absorbs that on 2–3 vCPU.
**Postgres is always the bottleneck, never Go.**

### Data volume

| Table | 25k students | 180k students |
|---|---|---|
| Attendance (period-wise, 8/day × 220 days) | 44M rows/yr | 316M rows/yr |
| Exam marks (8 subj × 6 exams) | 1.2M/yr | 8.6M/yr |
| Fee transactions | 300k/yr | 2.2M/yr |
| Notification log | ~30M/yr | ~200M/yr |

**Non-negotiable consequences:**
- `attendance` and `notification_log` are **monthly-partitioned from the first
  migration**, per schema. Retrofitting partitioning onto a live 40M-row table
  costs a maintenance window; doing it at zero rows costs nothing.
- **Reports always run on a read replica.** A marks-day report must never compete
  with attendance writes.

---

## 4. Architecture decisions

Each row is a decision already made, with the reason. Do not change without cause.

| Area | Choice | Why |
|---|---|---|
| **Repo layout** | Turborepo monorepo, 2 deployables: `apps/web` (Next.js) + `apps/mobile` (Expo), shared `packages/{types,api-client}` | One source of truth for types/API/validation without forcing one UI layer on both. |
| **Web framework** | **Next.js 15 (App Router)** | Decisive factor: the Front CMS module needs a public, SEO-indexable school website — a Vite SPA is a blank `<div>` to a crawler. Also: per-route code splitting across 36 modules (a single SPA bundle would be enormous for teachers on 4G), and Route Handlers give a BFF for the httpOnly cookie auth model. `output: 'standalone'` → no Vercel lock-in. |
| Rejected: plain React + Vite | | Simpler for a *pure* admin panel, but the CMS module is in scope. |
| Rejected: Angular | | Genuinely well-suited to large CRUD admin in isolation. Rejected because mobile is React Native — React on web means the same hooks, TanStack Query semantics, Zod schemas, and `react-hook-form` across both. Angular would mean maintaining RxJS + hooks paradigms simultaneously for a small team across 36 modules. |
| **Mobile** | **Expo (managed) + expo-router, ONE role-aware app** | Same binary for parent/student/teacher/admin; nav tree switches on role. Kills the 4-app maintenance smell. EAS Update ships fixes without store review. |
| Rejected: single Expo + react-native-web for both | | Saves ~20% code, costs the entire admin UX (no real virtualized table, poor `<table>` semantics, print/PDF pain). Admin work is data-dense: fee ledgers, mark registers, timetable builders. |
| **Web data layer** | TanStack Query + TanStack Table + Tailwind (shadcn/ui when the component surface grows) | |
| **Backend framework** | **Gin** | It is `net/http`-native — every Go middleware, OTel instrumentation, `gorilla/websocket`, `httptest` works unmodified. Fiber sits on `fasthttp`, forking the ecosystem (own ctx, own websocket, own test story) for throughput we will never be I/O-bound enough to need. Deeper hiring pool. |
| **API style** | REST + OpenAPI 3.1 as source of truth → codegen TS client (from R5; hand-written until then) | gRPC rejected (no polyglot consumers). GraphQL rejected (field-level RBAC across 36 modules is a tax with no payoff here). |
| **Deployment shape** | **Modular monolith**, one binary, three run modes (`api`, `worker`, `scheduler`) | At 180k students you are at ~400 rps peak — nowhere near needing service decomposition. Module boundaries enforced in code (`modules/fees` may not import `modules/hr` internals, only its service interface), so any module can be lifted out later without a rewrite. Microservices at MVP would mean distributed transactions across fee↔ledger↔passbook for zero benefit. |
| **Database** | **PostgreSQL 17, single. No MongoDB.** | JSONB covers every flexible-field need (custom admission fields, HPC rubrics, board templates) with GIN indexing. The reporting workload wants window functions, CTEs, partial indexes, `tsvector`. Mongo for logs/reports would add a second consistency model and remove joins from exactly the tables reports need to join. |
| Analytics escape hatch | Deferred. If report latency breaks → **ClickHouse** via CDC, not Mongo | Do not build at MVP. |
| **Auth** | JWT access (15 min, **RS256**) + **rotating refresh token in Postgres** with reuse detection; Redis holds the access-token denylist | Stateless access keeps the API horizontally scalable; DB-backed refresh gives real logout, device list, instant revocation. Pure sessions rejected: web + mobile + WhatsApp-bot callers all need bearer tokens. |
| **RBAC** | DB-backed `roles → permissions + scope`, cached in Redis, checked by Gin middleware **and** re-scoped at the repository | The product ships a Roles & Permissions settings screen, so permissions must be editable at runtime — that rules out compile-time Casbin policy files. Scope enum: `own` / `branch` / `school`. |
| **Cache** | Redis 7 (Valkey on AWS) | Permission sets, timetable lookups, tenant config, rate limiting, payment-webhook idempotency keys. |
| **Queue / jobs** | **Asynq** (Go, Redis-backed) | Retries + backoff + cron scheduling + web UI in one dependency, and it is provider-portable. SQS+EventBridge rejected: more wiring, AWS lock-in. Kafka/RabbitMQ unjustified for a single service. Queues: `critical` (OTP, payment webhooks) / `default` (notifications, reports) / `low` (bulk imports, digests, gov sync) with weights 6/3/1 — a 5,000-parent circular must never delay a payment webhook. |
| **Realtime** | `gorilla/websocket` hub + Redis Pub/Sub for cross-instance fan-out | Works because Gin is net/http. Falls back to Expo push when the socket is closed. |
| **File storage** | **S3 API only.** Cloudflare R2 at Stage D (zero egress, 10 GB free) → S3 + CloudFront at Stage S | Never an R2- or AWS-specific SDK. Pre-signed uploads direct from client — 5,000 student photos must not stream through the API. Private docs stay ACL-private, access brokered so RBAC applies. |
| **Payments** | Razorpay | UPI-first, mandates for term fees, best India DX. Webhook-driven ledger posting, idempotent. |
| **Communications** | WhatsApp Cloud API (Meta direct, not a BSP) + MSG91 for SMS/DLT + Expo Push + SES — **all behind one `NotificationService`** with per-event templates and channel fallback | This is the fix for the incumbent's "SMS Module": SMS becomes a channel, not a screen. |
| **Observability** | OpenTelemetry SDK from commit 1; structured JSON logs to stdout; Sentry free tier | Stage D pipes logs to a file, Stage S to CloudWatch — zero code change. |
| **IaC** | Terraform, introduced at Stage S only | Premature at Stage D. |
| **CI/CD** | GitHub Actions → build image → registry → deploy; EAS Build for mobile; migrations as a pre-deploy job | |

---

## 5. Multi-tenancy — the most important decision

**School = isolation boundary (Postgres schema). Branch = sub-division
(`branch_id` + RLS inside that schema).**

```
control (schema)          tenants · users · auth · refresh_tokens · permissions · audit_log
  ├── school_dps_ranchi   branches · roles · role_permissions · settings · <all domain tables>
  │     ├── branch_id=1   Main Campus
  │     ├── branch_id=2   Junior Wing
  │     └── branch_id=3   Hostel Campus
  ├── school_stxavier     …
  └── school_… (N)
```

**This reverses an earlier draft that chose shared-schema + `tenant_id`.** That
draft was reasoned on "many small tenants"; the real premise is "few, very large
tenants", which flips it:

| Why schema-per-school wins at this scale | |
|---|---|
| **Table sizes stay sane** | Shared-schema at 180k students = 300M+ attendance rows in one table, and every report query pays for it. Per-school, a 5k-student school's attendance is ~9M rows/yr — small indexes, good plans, fast reports. **Biggest single win given 15+ report types.** |
| **Migration fan-out is tractable** | 30–100 schemas, not 10,000 tenants. Parallelised, advisory-locked, minutes. This was the original objection and it evaporates at this tenant count. |
| **Blast radius** | A missing `WHERE tenant_id` cannot leak School A's marks into School B. With 3k–10k-student schools, one leak is existential. |
| **Per-school export / backup / offboarding** | `pg_dump -n school_x`. Enterprise contracts will ask for this. |
| **Connections don't explode** | All schemas live in **one database** → one pgx pool, `SET LOCAL search_path` per request. Database-per-school would explode connection counts; schema-per-school does not. |
| **Cross-branch rollup still works** | The trust-level "all branches" dashboard is a query *within* one schema across `branch_id`. No cross-schema UNION needed. |

### Isolation tiers (built in now, sold later)

| Tier | Who | Shape |
|---|---|---|
| **Pool** (default) | Every school, 3k–10k | Shared compute + shared RDS instance, own schema |
| **Bridge** | >15k students or a perf SLA | Shared compute, **own RDS instance**, identical schema code |
| **Silo** | Trust contractually demanding dedicated infra | Own VPC/RDS/tasks, own Terraform workspace, priced 3–4× |

Promotion between tiers is `UPDATE control.tenants SET dsn = '...'` — **not a
refactor** — because all tenant access goes through `TenantResolver`, which
returns `(pool, schema)`. Never introduce a global `*pgxpool.Pool` for tenant data.

### ⚠️ The pgx footgun (already handled — do not undo)

With schema-per-tenant and `SET search_path`, pgx's implicit prepared-statement
cache is a **cross-tenant data-leak bug**: the cache is keyed on SQL text, so a
statement prepared while `search_path=school_a` can be reused when
`search_path=school_b` and still read school A's tables.

Fix in place: `DefaultQueryExecMode = QueryExecModeExec`,
`StatementCacheCapacity = 0`, `DescriptionCacheCapacity = 0`
(`internal/platform/database/postgres.go`). Costs one extra round trip per query.
Do not "optimise" this away.

---

## 6. Infrastructure — three stages

### Why AWS (decision changed mid-planning)

The first recommendation was DigitalOcean Bangalore on raw cost (~50% cheaper).
It was changed to **AWS ap-south-1 (Mumbai)** for two reasons that outweigh price:

1. **Procurement optics / DPDP Act 2023.** Schools and trusts ask "where is our
   data". "AWS Mumbai" ends the conversation; "DigitalOcean Bangalore" starts one.
2. **AWS Activate credits** ($1k–$5k self-serve, $25k–$100k via accelerator/VC)
   make year one effectively free. Apply the day you incorporate.

**Hetzner was rejected for production: no India region.** It remains the right
choice for the pre-funding demo, where latency is irrelevant.

### Stage D — Demo / pre-funding · **$0–8/mo**

Goal: a live URL you can show a principal at 11 AM on a Tuesday **without a cold
start**. This rules out most free serverless tiers (Render free spins down after
15 min idle, Supabase free pauses after a week, Neon autosuspends — each costs a
20-second dead screen in front of a buyer).

**One small VPS running the exact `docker-compose.yml` that later runs on EC2.**

| Component | Choice | Cost |
|---|---|---|
| Compute | Hetzner CX32 (4 vCPU / 8 GB) | ~$7.50/mo |
| Alternative | Oracle Cloud Always Free (4 ARM OCPU / 24 GB, **has Mumbai + Hyderabad**) | $0 (capacity flaky; take it if you get it) |
| Postgres 17, Redis, Go API, workers, Next.js | Containers in compose | $0 |
| Reverse proxy + TLS | Caddy (auto Let's Encrypt) | $0 |
| DNS / CDN / WAF | Cloudflare free | $0 |
| Object storage | Cloudflare R2 (10 GB free, zero egress) | $0 |
| Mobile | Expo Go + EAS Update (no store submission yet) | $0 |
| Payments / WhatsApp / email | Razorpay **test mode**, Meta Cloud API **test number**, Resend free | $0 |
| Errors / uptime / backups | Sentry free, Uptime Kuma, nightly `pg_dump` → R2 via cron | $0 |

**Demo seed data:** 2 schools × 3 branches × ~400 students, one full academic year
of attendance/marks/fees backfilled. Enough that reports look alive, small enough
that the DB is <200 MB. Keep a separate `seed:loadtest` target for 10k students —
needed before Stage S, not now.

**Deliberately skipped at Stage D:** Terraform, Multi-AZ, read replicas, RDS
Proxy, k8s. None of it changes application code.

### Stage P — Pilot (first 1–2 paying schools) · **$30–60/mo**

- VPS → Hetzner CCX23 dedicated (4 vCPU / 16 GB) or DO Bangalore 8 GB for latency
- Postgres still in compose, but **WAL archiving + hourly `pg_dump` to R2 +
  weekly restore drill**
- Optional read-only Postgres replica container if marks-day hurts
- Razorpay live, verified WhatsApp business number, DLT-registered SMS sender
- Real EAS builds → Play Store ($25) / App Store ($99/yr)

**Leave Stage P when any one of:** 3rd paying school · >8k total students · a
contract demanding an uptime SLA or data residency · funding/Activate credits.

### Stage S — Production on AWS ap-south-1

| Need | Service | Note |
|---|---|---|
| Compute (S1) | **EC2 + Docker Compose** | Not Fargate, not EKS. Same compose file. |
| Compute (S2) | **ECS Fargate** (api / worker / scheduler) | No control-plane fee, no node babysitting. EKS only if you need k8s primitives. |
| Postgres | **RDS** Multi-AZ + read replica | PITR + automated failover is the thing worth paying for. |
| Redis | **ElastiCache (Valkey engine)** | ~20% cheaper than Redis OSS engine. |
| Files | **S3 + CloudFront** | See egress trap below. |
| Queue | **Keep Asynq on Redis** | Not SQS — portability + built-in cron/retries. |
| Secrets | SSM Parameter Store (free) at first; Secrets Manager later | |
| Email | SES ($0.10/1000) | |
| LB | ALB + ACM certs | WebSocket-capable. |
| DNS/WAF | **Keep Cloudflare in front** | Free WAF/DDoS beats Route53 + AWS WAF at this stage. |
| Logs | CloudWatch, 14-day retention → self-hosted Grafana stack if it bills badly | |
| Registry/CI | ECR + GitHub Actions **OIDC** (no long-lived keys) | |

**Cost (USD/mo, on-demand):**

| Component | S1: 5 schools / 25k students | S2: 30 schools / 180k students |
|---|---|---|
| Fargate (api ×2, worker ×2 Spot, scheduler ×1) | ~$150 | ~$500 |
| RDS Multi-AZ + read replica + storage | `m7g.large` MAZ $208 + replica $104 + $30 = **$342** | `m7g.2xlarge` MAZ $830 + 2 replicas $420 + $115 = **$1,365** |
| ElastiCache | ~$75 | ~$200 |
| ALB + data | ~$30 | ~$150 |
| S3 + CloudFront | ~$60 | ~$300 |
| **NAT Gateway** ⚠️ | ~$70 | ~$100 |
| SES / ECR / SSM / CloudWatch | ~$45 | ~$160 |
| Cloudflare | $20 | $20 |
| **Total** | **~$800** | **~$2,800** |

At ₹120/student/yr: S1 ≈ $3k/mo revenue (infra 26% — acceptable while credits
cover it), S2 ≈ $21k/mo revenue (infra 13% — healthy).

**Three AWS traps to design around:**
1. **NAT Gateway** — $33/AZ/mo *plus* $0.045/GB processed. Add VPC Gateway
   Endpoints for S3 and Interface Endpoints for ECR/Secrets immediately, or run
   tasks in public subnets behind strict SGs.
2. **S3 egress $0.109/GB** — parent apps hammer student photos. Serve everything
   through CloudFront (first 1 TB/mo free forever); never hand out raw `s3://`
   URLs; `Cache-Control: max-age=31536000` on immutable media. If media egress
   dominates, keep public media on R2 (zero egress) — it is a config change.
3. **RDS Proxy** ($0.015/vCPU-hr) once past ~20 schools, or Fargate task churn
   walks into `max_connections`. Take a Savings Plan on RDS after two weeks of
   stable sizing — RDS is ~45% of the bill.

### Portability rules (why migration is a weekend, not a rewrite)

Non-negotiable from commit 1 — all cheap now, expensive to retrofit:

1. Schema-per-school + `TenantResolver` **even with 2 demo schools**
2. All config via env vars; zero hardcoded hosts
3. **S3 API only** (`aws-sdk-go-v2` with custom endpoint) — never R2-specific SDKs
4. Migrations from `000001`, applied per schema, **never manual SQL**
5. Attendance + notification_log partitioned by month from the first migration
6. **No platform-native services** — no Lambda handlers, no DynamoDB, no Cognito,
   no Step Functions, no Vercel-only APIs
7. Asynq on Redis, not SQS
8. Structured JSON logs to stdout + OTel SDK

### Stage S migration runbook

1. Terraform the target (VPC, ECS, RDS, ElastiCache, ALB+ACM, S3, ECR, SSM)
2. Push images to ECR (same Dockerfiles, tag = git SHA)
3. `migrate up` per schema against fresh RDS — proves migrations are replayable
4. `rclone sync r2:bucket s3:bucket` days early, re-sync delta at cutover
5. **Dry run twice**: restore last night's dump into RDS, point a staging ALB at
   it, run smoke + a real report
6. **Cutover** Sunday night: drop Cloudflare DNS TTL to 60s a day prior →
   maintenance page → final `pg_dump`/`pg_restore` (a few GB = 20–40 min) →
   rclone delta → flip DNS → smoke. **Realistic window: 60–90 min.**
7. **Rollback** = keep the VPS untouched for 7 days; flip DNS back
8. Post-cutover: RDS PITR + snapshots, CloudWatch alarms, VPC endpoints, Savings Plan

Use logical replication for near-zero downtime **only if** the dump exceeds ~50 GB.

### Cost trajectory summary

| Stage | Scale | Monthly |
|---|---|---|
| D — Demo | 2 seeded schools, ~800 fake students | **$0–8** |
| P — Pilot | 1–2 real schools, 3–8k students | **$30–60** |
| S1 — Production | 5 schools, 25k students | **~$800** (likely $0 net with Activate credits) |
| S2 — Growth | 30 schools, 180k students | **~$2,800** |

---

## 7. System architecture

```mermaid
flowchart TB
    subgraph Clients
        W["Web — Next.js<br/>Admin / Accountant / Teacher / Librarian"]
        M["Mobile — Expo RN<br/>role-aware: Parent / Student / Teacher / Admin"]
        WA["WhatsApp<br/>parents & staff"]
    end

    CF["Cloudflare — DNS · CDN · WAF · DDoS"]
    RP["Caddy (Stage D/P) / ALB (Stage S)"]

    subgraph API["Go / Gin modular monolith"]
        MW["Middleware: JWT verify → tenant resolve → RBAC → audit"]
        H["Module handlers → services → repositories"]
        WS["WebSocket hub — chat · live notifications"]
        BOT["Bot orchestrator — NL → report query"]
    end

    WRK["Asynq workers<br/>notifications · reports · reminders · gov-sync"]

    PG[("PostgreSQL 17<br/>schema per school · branch RLS<br/>partitioned attendance & logs")]
    RD[("Redis — cache · queue · pubsub · ratelimit")]
    OS[("R2 / S3 — docs · media · certificates")]

    subgraph Ext["Third parties"]
        RZP["Razorpay"]
        WAC["WhatsApp Cloud API"]
        SMS["MSG91 — SMS/DLT"]
        PUSH["Expo Push"]
        LLM["LLM API"]
        GOV["UDISE+ · APAAR · DigiLocker"]
    end

    W --> CF
    M --> CF
    CF --> RP --> MW --> H
    RP --> WS
    WA --> WAC
    WAC -- webhook --> BOT
    BOT --> H
    BOT --> LLM

    H --> PG
    H --> RD
    H --> OS
    H -- enqueue --> RD
    RD -- dequeue --> WRK
    WRK --> PG
    WRK --> WAC
    WRK --> SMS
    WRK --> PUSH
    WRK --> GOV
    WRK --> OS

    H --> RZP
    RZP -- webhook --> RP
    RD -. pubsub .-> WS
```

---

## 8. Module inventory (37 flows, all mapped)

Full Mermaid flowcharts exist for each. Grouped as built:

**A. Foundation (5)** — Auth+RBAC · School onboarding & multi-branch · Session &
Batch · e-Records · System Settings

**B. Core Academic (9)** — Student Management (enquiry→enrolment) · Academics
(structure + promotion) · Timetable Generator · Attendance · Homework ·
Examination · Online Examination (CBT) · Library · Certificates & ID cards

**C. Financial (7)** — Fee Collection · Online Fee Payment · Income · Expense ·
Payroll · Money Map · Passbook

> **Critical design note:** these seven are **not independent modules**. They are
> seven views over **one double-entry ledger** (`ledger_entries` with `account_id`,
> `debit`, `credit`, `ref_type`, `ref_id`, `branch_id`). Every financial action
> posts a balanced pair. Money Map is the aggregation query; Passbook is the
> chronological query. Building them as separate tables is exactly how the
> incumbents end up with reports that do not reconcile. **Build the ledger first,
> in R3, before Fee Collection.**

**D. Admin / HR / Ops (6)** — HR & staff lifecycle · Staff Attendance · Teacher
Leave · Transport · Hostel · Inventory

**E. Communication / Engagement (8)** — Notification Service (unified) · Notice
Board · Chat · Social Post · Video Class · Front CMS & Website · Mobile app shell
(one role-aware app) · Reports & Report Builder

**F. AI (2)** — WhatsApp AI Bot · AI Support Bot

> **Guardrail for both AI modules:** the LLM **never writes SQL**. It selects from
> a registry of parameterised queries; RBAC is enforced *after* intent resolution,
> not by the model. Every prompt, resolved query and result is written to
> `audit_log`.

**Two deliberate consolidations vs the incumbent:**
- SMS/WhatsApp/Push/Email → one Notification Service (SMS is a channel, not a module)
- 4 mobile apps → 1 role-aware app

**Role → mobile surface map:**

| Role | Surfaces |
|---|---|
| Parent | Children switcher, fees + online pay, attendance, marks/report card, homework, timetable, notices, chat with class teacher, transport live track, leave request |
| Student | Attendance, marks, homework submit, timetable, online exam, library, notices, social feed |
| Teacher | Mark attendance, homework create/evaluate, marks entry, timetable + substitutions, apply leave, chat, notices, video class |
| Admin / Accountant | Dashboard KPIs, fee collection, approvals, defaulter list, staff attendance, quick reports, broadcast |

---

## 9. Differentiating features (not in the incumbent's brochure)

| # | Feature | Problem solved | Why competitors are weak | Complexity |
|---|---|---|---|---|
| 1 | **Compliance Autopilot** — APAAR generation/linking, UDISE+ prep + validation, DigiLocker issuance | Mandatory for Cl. 9/11 registration and Cl. 10/12 boards from 2026; done today as manual Excel + portal entry | Incumbents ship a CSV export button. Nobody owns pre-validate → fix in-app → submit → reconcile rejections → per-student status. Requires maintenance against changing government schemas. | **High** |
| 2 | **NEP 2020 Holistic Progress Card engine** — configurable rubrics, multi-rater (peer/self/parent), competency mapping | NEP replaces marks-only cards; schools produce them in Word today | Needs a rubric engine, not a report template. Retrofitting into a 10-year-old marks→grade schema is genuinely hard. **Greenfield advantage.** | **High** |
| 3 | **Fee Recovery Engine** — defaulter prediction + automated dunning ladder + self-serve payment plans | Fee collection is the #1 pain a principal pays to fix; 10–20% overdue is normal | Everyone has "send reminder". Nobody scores *who* will default (payment history, sibling behaviour, attendance drop, past bounce) or sequences escalation automatically. | **Medium** |
| 4 | **Teacher AI Co-pilot** — question paper generation from syllabus + blueprint, lesson plans, HPC remark drafting, rubric generation, answer-sheet OCR | Teachers lose 6–10 hrs/week to paperwork; 40 students × 3 terms of remarks is pure drudgery | Teachmint's EduAI is tied to their hardware. Remark generation **grounded in that student's actual attendance/marks/homework record** is something only the ERP can do — generic ChatGPT cannot. | **Medium** |
| 5 | **Student Risk Radar** — early warning on dropout, academic decline, attendance erosion, fee-driven exit | Schools discover problems when a student leaves; retention is revenue | PowerSchool does this at enterprise price; Indian mid-market does not. All signals already in Postgres. **Starts as a transparent weighted score — no ML infra needed.** | **Medium** |
| 6 | **Transactional WhatsApp** — pay fees, apply/approve leave, request TC, approve expenses, accept substitutions | Parents in tier-2/3 India don't install apps or remember passwords; WhatsApp has ~100% adoption | Every vendor treats WhatsApp as an outbound pipe. Two-way needs phone-identity binding, per-role RBAC on the bot, idempotent execution. **This overtakes the incumbent's one genuine edge.** | **Medium** |
| 7 | **Admissions CRM** — funnel, source attribution, AI lead scoring, follow-up automation, seat/waitlist forecasting | Admissions season *is* the revenue event; run on a register and a WhatsApp group today | CRM thinking in a domain that has never had it. The one module the school *owner* cares about personally. | **Medium** |
| 8 | **Transport Safety Suite** — live GPS + ETA, geofence board/deboard alerts, driver behaviour scoring, document-expiry compliance, SOS | Highest-emotion issue for parents; regulatory exposure post-incident | Competitors resell a disconnected third-party GPS vendor. Native means "Aarav boarded at 7:42" lands in the same app as his marks. | **Medium** |

**Sequencing logic:** lead sales with #1 and #2 (deadline-driven compliance, not
preference). Close with #3 and #7 (ROI story). Demo with #4 and #5. #6 is
defensive and non-optional.

**Deliberately excluded:** LMS/content library (Teachmint has funding + hardware;
unwinnable head-on), fee financing/lending (needs an NBFC partner), biometric
hardware (capex + field support), generic AI chatbot (only grounded AI is hard to copy).

---

## 10. Build roadmap

| Phase | Modules | Why this order | Effort |
|---|---|---|---|
| **R0** ✅ **DONE** | Repo scaffold both sides, Docker Compose, CI-ready, control schema + `TenantResolver`, per-schema migrations, **Auth + RBAC**, school/branch onboarding, System Settings base, audit log, object storage, Notification skeleton, OTel/Sentry hooks | Nothing else can be built or tested without tenancy, identity and permissions. The only phase that cannot be retrofitted. | L |
| **R1** ✅ **DONE** | Academic sessions, Academics (classes/sections/subjects), Staff, **Student Management** (admission → enrolment → guardians), **bulk import engine** | Every downstream module keys off `student_id`, `section_id`, `session_id`. The import engine landed here because students are the first and largest import, so R2–R11 each add an importer rather than an uploader. | L |
| **R2** ✅ **DONE** | **Attendance** (student + staff), school calendar, **tenant-aware worker**, Notice Board, **notification outbox** with channel fallback, mobile shell | First daily-use module and the reason parents install the app. Proves the whole stack end-to-end. Establishes adoption before asking parents to pay through it. | M |
| **R3** ✅ **DONE** ⟵ *demo cut line* | **Double-entry ledger core**, Fee Collection, Online Fee Payment, Passbook, receipts | The #1 buying reason. Ledger first so C3–C6 are views, not new tables. **R0–R3 = sellable demo + pilot MVP.** | L |
| **R4** ⬅ **NEXT** | Timetable Generator, Homework, teacher app surfaces, substitution basics | Teachers are the adoption bottleneck — if they don't log in, attendance rots. Timetable must precede exams and substitution. | M |
| **R5** | Examination, Certificates & ID cards, **Report Builder** | Exams need roster + attendance (eligibility) + fees (dues check). Report Builder lands here because it finally has three real datasets — and it is a prerequisite for the WhatsApp bot. | L |
| **R6** | Income, Expense, HR, Staff Attendance, Teacher Leave, **Payroll**, Money Map | One dependency chain: payroll needs staff attendance + approved leave; Money Map needs every ledger posting to exist. **R0–R6 = full parity product.** | L |
| **R7** | **APAAR + UDISE+ + DigiLocker Autopilot**, **NEP Holistic Progress Card** | Needs complete student master (R1), attendance (R2), assessment (R5). First thing after parity because it is the switching trigger. | L |
| **R8** | Fee Recovery Engine, Admissions CRM, **Transactional WhatsApp** | Pure workflow over existing data — best effort-to-revenue ratio. Needs the Report Builder registry (R5) and payment flows (R3) as action targets. | M |
| **R9** | Library, Transport + Safety Suite, Hostel, Inventory | Independently sellable add-ons; not every school buys them; none block anything. Mostly CRUD by this point. | M |
| **R10** | Teacher AI Co-pilot, Student Risk Radar, AI Support Bot, Chat, Social Post | Each is only as good as the data underneath. Risk Radar needs ≥1 term of history. Building early produces demos that fall over on real data. | M |
| **R11** | Online Examination, Video Class, Front CMS & Website | Lowest value per unit effort. Ship when a customer asks. | M |

**Cut lines:** demo = R0–R3 (Stage D) · first paying school = R0–R6 (Stage P) ·
parity + wedge = R0–R8 (Stage S1) · full product = R0–R11.

**Rule:** one module fully done (BE + FE + RBAC + tests) before the next. Within a
phase, modules may interleave; across phases, they may not.

---

## 11. What exists today (R0 + R1 + R2)

### 11.1 `school-erp-backend/` — Go 1.26, Gin

```
cmd/
  api/         HTTP server
  worker/      Asynq consumer (critical/default/low, weights 6/3/1) + cron scheduler
  migrate/     -target=control|tenants|all — fans out across every school schema
  bootstrap/   creates the first platform admin
  seed/        demo login per role (dev only), links them to staff/student records
  enqueue/     runs any background job by hand — ops and testing
internal/
  tasks/            task-type constants shared by api (enqueue) and worker (handle)
  config/           every Stage D→P→S difference lives here and nowhere else
  httpx/            response envelope, request context, Actor, Tx accessor
  middleware/       request id, recovery, logging, CORS, auth, tenant tx, RBAC, audit
  modules/
    auth/           login, refresh rotation + reuse detection, logout, change pw, me
    rbac/           role → permission resolution, Redis-cached, explicit invalidation
    tenant/         school provisioning, branches, roles
    session/ academics/ staff/ student/ imports/     R1
    attendance/     register, calendar, staff attendance          R2
    notice/         notice board + notification outbox + dispatcher R2
  platform/
    cache/          Redis: token denylist, permission cache, login throttle
    database/       Cluster, TenantResolver, per-schema migrator, embedded SQL
    notify/         one Provider per channel + ordered fallback registry  R2
    worker/         tenant-aware job runtime: envelope → resolve → tenant tx  R2
    storage/        S3 API only, presigned put/get
  router/           the entire middleware chain, declared once
pkg/
  jwtx/ logger/ password/
Dockerfile · docker-compose.yml · Makefile · .env.example
```

**Route groups — every future module registers into exactly one:**

| Group | Chain | Use for |
|---|---|---|
| `public` | — | login, refresh, gateway webhooks |
| `platform` | auth + platform-admin | our console (school provisioning) |
| `protected` | auth + resolve tenant | reads needing no transaction (`/auth/me`) |
| `tenantScoped` | auth + resolve tenant + **open tx** | everything else |

`tenantScoped` opens **one transaction per request**, pinned to the school schema,
committed only on 2xx. Repositories take `httpx.Tx(c)`, **never a pool** — this is
what makes it structurally impossible for one request to touch two schools.

**Endpoints implemented** (64 routes; `control` at migration 5, tenant at 8,
29 tables per school schema plus monthly `student_attendance` partitions):

```
# auth
POST   /api/v1/auth/login | /refresh                     public
POST   /api/v1/auth/logout | /change-password            protected
GET    /api/v1/auth/me                                   protected

# platform console (no tenant context)
GET|POST /api/v1/schools                                 platform

# R0 — tenant
GET|POST /api/v1/branches            tenant.read | tenant.manage
GET      /api/v1/roles               role.read

# R1 — sessions
GET|POST /api/v1/sessions            session.read | session.manage
GET      /api/v1/sessions/active     session.read
POST     /api/v1/sessions/:id/activate  session.manage

# R1 — academics
GET|POST /api/v1/classes                       academics.read | academics.manage
GET|POST /api/v1/classes/:id/sections          academics.read | academics.manage
POST     /api/v1/classes/:id/subjects          academics.manage
GET|POST /api/v1/subjects                      academics.read | academics.manage

# R1 — staff
GET|POST  /api/v1/staff              staff.read | staff.manage
GET|PATCH /api/v1/staff/:id          staff.read | staff.manage
GET       /api/v1/staff/teachers     staff.read

# R1 — students
GET|POST  /api/v1/students                 student.read | student.manage
GET|PATCH /api/v1/students/:id             student.read | student.manage
POST      /api/v1/students/:id/transfer    student.manage
GET|POST  /api/v1/students/:id/guardians   guardian.read | guardian.manage

# R1 — bulk import
GET|POST /api/v1/imports                     import.read | import.execute
GET      /api/v1/imports/:id                 import.read
GET      /api/v1/imports/:id/rows            import.read
GET      /api/v1/imports/:id/errors.csv      import.read
GET      /api/v1/imports/templates/:entity   import.read
POST     /api/v1/imports/:id/commit          import.execute

# R2 — attendance
GET  /api/v1/attendance/roster        attendance.read    ?section_id=&date=&period=
POST /api/v1/attendance/mark          attendance.mark
GET  /api/v1/attendance/summary       attendance.read    ?section_id=&from=&to=
GET  /api/v1/attendance/student/:id   attendance.read    ?from=&to=
GET  /api/v1/attendance/staff         staff_attendance.read
POST /api/v1/attendance/staff/mark    staff_attendance.mark

# R2 — calendar
GET         /api/v1/calendar/settings       calendar.read
GET|POST    /api/v1/calendar/holidays       calendar.read | calendar.manage
DELETE      /api/v1/calendar/holidays/:id   calendar.manage

# R2 — notices
GET|POST    /api/v1/notices             notice.read | notice.manage
GET|PATCH   /api/v1/notices/:id         notice.read | notice.manage
POST        /api/v1/notices/:id/publish notice.publish
POST        /api/v1/notices/:id/read    notice.read

# R2 — inbox (no permission: every authenticated user has one)
GET    /api/v1/notifications
GET    /api/v1/notifications/unread-count
POST   /api/v1/notifications/:id/read
POST   /api/v1/devices
DELETE /api/v1/devices/:token

GET /healthz   GET /readyz
```

**Background jobs** (`internal/tasks`, handled in `cmd/worker`):

| Task | Trigger | Notes |
|---|---|---|
| `maintenance:partitions.ensure` | cron `0 3 25 * *`, fans out over every tenant | creates 4 months of `student_attendance` partitions ahead |
| `notify:send` | api, after a publish **commits** | drains one school's outbox |
| `notify:tick` | cron `*/5 * * * *`, fan-out | publishes due scheduled notices, retries stuck rows |
| `attendance:absence.alerts` | manual today (`enqueue`) | resolves absentees → outbox rows, deduped per student per day |

**Migrations shipped:**
- `control/000001_init` — tenants, permissions, users, refresh_tokens,
  **partitioned** audit_log, `ensure_monthly_partitions()`
- `control/000002_seed_permissions` — 9 R0 permission codes
- `control/000003_audit_partitions` — repairs pre-fix databases
- `control/000004_seed_permissions_r1` — 14 R1 permission codes
- `tenant/000001_init` — branches, roles, role_permissions, settings,
  `current_branch_scope()`, **8 seeded system roles**
- `tenant/000002_seed_role_permissions` — R0 default grants
- `tenant/000003_academic_core` — sessions, departments, designations, staff,
  classes, sections, subjects, class_subjects, student_categories, houses,
  students, student_enrollments, guardians
- `tenant/000004_imports` — import_jobs, import_rows
- `tenant/000005_seed_role_permissions_r1` — R1 default grants
- `control/000005_seed_permissions_r2` — 10 R2 permission codes (33 total)
- `tenant/000006_attendance` — per-schema `ensure_monthly_partitions()`,
  holidays, attendance_settings, **partitioned** student_attendance,
  staff_attendance
- `tenant/000007_seed_role_permissions_r2` — R2 default grants
- `tenant/000008_notices` — notices, notice_targets, notice_reads,
  notifications, device_tokens

**Permissions granted per role** (verified in a live schema): super_admin 33,
admin 29, receptionist 13, teacher 10, accountant 10, parent 8, student 7,
librarian 5.

**R1 modelling decisions that later phases depend on:**
- A student's class/section is **not** on `students`. It is a row in
  `student_enrollments` per session, which is what makes promotion, repetition
  and mid-year transfer expressible and keeps last year's placement answerable.
  Attendance (R2), fees (R3) and exams (R5) all join through that table.
- `classes.level` is numeric so promotion is arithmetic, not a Roman-numeral
  lookup. Pre-primary goes negative: Nursery -2, LKG -1, UKG 0.
- The **branch is derived from the class** on admission rather than taken from
  the request body; a class belongs to exactly one branch, so accepting both only
  created a way for them to disagree.
- `httpx.BranchFilter` turns a permission's scope into a query filter. Two rules
  applied everywhere: a branch-scoped user's `branch_id` in a request body is
  ignored rather than trusted, and a record outside scope returns **404, not
  403** — a 403 confirms the record exists.
- **`own` scope is enforced in the repository**, not the middleware: students see
  themselves, parents see students they are a guardian of.

**Import engine** (`internal/modules/imports`) — one generic engine, each module
registers an `Importer` (Entity, Columns, Validate, Commit). Registered: classes,
staff, students. Key properties:
- Two-phase by construction: jobs are created `dry_run` and only write when
  `commit` is called, so a file is always previewed.
- Rows upsert on their natural key (`admission_no`, `employee_code`), which is
  what makes `strict` a safe default — fixing and re-uploading cannot duplicate.
- Duplicates *within one file* are caught during validation; a unique index only
  notices the second occurrence after the first has been written.
- Foreign keys resolve during validation, so "class IX section C does not exist"
  appears in the preview rather than failing mid-write.
- The error report is generated on demand from staging (no storage dependency,
  cannot go stale) and cells starting `= + - @` are apostrophe-prefixed, since a
  downloaded report echoing imported data is a formula-injection path.
- **Runs inside the HTTP request**, capped at `MaxRows = 5000`. The worker became
  tenant-aware in R2, so moving execution to Asynq is now genuinely a call-site
  change — the blocker is gone but the move has not been made.

**R2 modelling decisions that later phases depend on:**
- `student_attendance` is keyed `(attendance_date, enrollment_id, period)` and
  **partitioned by month from its first migration**, while empty. Enrolment
  rather than student, so a mid-year section change does not rewrite history.
  Period in the key (0 = whole day), so a school can switch daily↔period mode
  without a migration. Re-marking is an upsert, so a student can never be both
  present and absent for one period.
- `staff_attendance` is deliberately **not** partitioned — ~60k rows/year against
  ~9M. R6 payroll reads it by month.
- **The calendar is the denominator.** `holidays` + `attendance_settings.
  weekly_offs` produce `working_days`; every percentage divides by that, never by
  the number of days someone happened to mark. Verified: 1–29 Jul 2026 → 25.
- A day with several period marks rolls up to its **worst** status
  (`absent < half_day < late < leave < excused < present`) before counting, or a
  student present in 6 periods and absent in 2 lands in both buckets and
  percentages exceed 100.
- Teacher `attendance.mark` is **`own` scope**, resolved through `staff.user_id`
  to sections they are class teacher of *or* teach a subject in. A
  `class_subjects` row with `section_id IS NULL` covers every section of the
  class. Branch scope would let any teacher rewrite any register.

**Notification outbox** (`internal/modules/notice` + `internal/platform/notify`):
- Every outbound message is a `notifications` row **before** any provider is
  called. A crashed worker retries from the table, an outage is a status, and
  "did the parent get it" is a `SELECT`.
- `ClaimPending` uses `FOR UPDATE SKIP LOCKED` — two workers claim disjoint
  batches. Without it the second blocks on the first and the concurrency is a
  lie.
- `attempts` increments **on claim, not on failure**, so a message that crashes
  the worker exhausts its attempts instead of poisoning the queue forever.
- `dedupe_key` is `(student, date)` for absence alerts: a re-marked register, a
  retried job and a twice-firing cron collapse to one message.
- Channels are an ordered list per message; the registry walks it until one
  accepts. Unconfigured channels are **registered and decline explicitly** rather
  than being absent — `last_error` then reads "channel not configured" (a plan
  they have not bought) instead of "no provider" (which reads like a bug).
- `NOTIFY_LOG_CHANNELS` routes paid channels to a log provider. Defaults to all
  of them outside production and **none inside it**: a real school must never
  have its fee reminders "delivered" to a log line.
- Audience resolution reads **tenant tables only, never `control.users`** — a
  Bridge/Silo tenant is in a different database. That is why a `role` target
  accepts only `student`, `parent`, `staff`; anything narrower needs control and
  is refused with a 422 that says so.
- `httpx.CtxAfterCommit` runs the dispatch enqueue **after** the request
  transaction commits, so a job can never read rows that are about to roll back.

**Security properties implemented (do not regress):**
- argon2id (19 MiB, t=2, p=1) password hashing
- Timing-equalised login (dummy hash on user-not-found) — **has a test asserting
  the dummy hash actually reaches argon2**, because a malformed one would
  short-circuit and restore the enumeration oracle
- Account lockout (5 attempts) + per-IP throttle
- Refresh token stored as SHA-256; replay revokes the whole family
- Access-token denylist in Redis on logout
- Password change revokes all sessions
- Async audit log (never blocks or fails a request)

**Verified — static:** `go build ./...` · `go vet ./...` · `go test ./...` all clean.

**Verified — end to end against Postgres 17 in Docker, from a virgin volume:**

| Check | Result |
|---|---|
| Control migrations 1–3 apply | ✅ |
| Two schools provisioned into separate schemas, 8 seeded roles each | ✅ |
| Tenant migration fan-out across both schemas | ✅ |
| Cross-school isolation — school B's admin sees only school B's branches | ✅ at API **and** DB |
| Platform admin on a tenant route → `400 tenant_required` | ✅ |
| School admin on a platform route → `403 forbidden` | ✅ |
| Login non-enumerating (unknown user ≡ wrong password) | ✅ |
| Refresh rotation issues a new token | ✅ |
| Replaying a rotated refresh → `token_reuse_detected`, **whole family revoked** | ✅ |
| Logout denylists the access token (`200` → `401`) | ✅ |
| Audit rows written async and routed into the correct monthly partition | ✅ |

**Two defects were found and fixed on that first run** (commit `203c578`) — see §14.

**Verified — R2, against the same running stack:**

| Check | Result |
|---|---|
| `student_attendance` partitions created while empty (4 months + DEFAULT) | ✅ |
| Mark → re-mark corrects in place, never a second row | ✅ |
| Future date refused; enrolment from another section dropped, batch survives | ✅ |
| Weekly off detected (Sun 26 Jul → `closed_for: "Weekly off"`) | ✅ |
| Working days 1–29 Jul 2026 = 25 (29 days − 4 Sundays) | ✅ |
| Teacher denied a **same-branch** section they do not teach (`not_your_section`) | ✅ |
| Teacher allowed VIII-B via a `section_id IS NULL` subject assignment | ✅ |
| Unlinked teacher login fails closed (`no_staff_record`) | ✅ |
| Librarian marking attendance → `403`; parent reading another child → `404` | ✅ |
| `staff_attendance.worked_minutes` derived on write (09:20→15:40 = 380) | ✅ |
| Partition fan-out reached a tenant never touched via the API | ✅ |
| Publish → outbox → after-commit enqueue → worker delivered | ✅ |
| WhatsApp unconfigured → fell through to SMS, decline recorded in `last_error` | ✅ |
| Recipient with no login and no device → `skipped`, both declines recorded | ✅ |
| Absence alerts run twice → `queued: 1` then `queued: 0, already_sent: 1` | ✅ |
| Notice targeted at parents: admin + parent see it, teacher + librarian do not | ✅ |

**Verified — the full stack rebuilt from an empty Docker volume:**

Everything below was re-run after the host disk failure forced a Docker
reinstall, so it doubles as a from-scratch check of the documented setup path:
5 control migrations → bootstrap → provision 2 schools (8 tenant migrations
each) → seed → session/class/section/staff/2 students via the API.

| Check | Result |
|---|---|
| Absence alert carries the guardian's `user_id` | ✅ |
| …delivered over WhatsApp when configured | ✅ |
| …**falls through to `in_app` when every paid channel is unconfigured**, recording both declines, instead of `skipped` | ✅ |
| Alert lands in the parent's inbox with `unread: 2` | ✅ |
| Seeder honestly reports "no enrolled student with a guardian yet" on an empty school | ✅ |

**Still unverified:** the web and mobile **screens have never been driven through
a browser** against the running API. Every endpoint behind them has been, per
role, with curl. The wire contract (TS types mirroring Go DTOs) remains
hand-maintained.

**Three fixes landed while checking the role matrix row by row** — each was
invisible until something was actually run:

- `attendance.report` was a **dead grant**. The accountant held it, but
  `/attendance/summary` was gated on `attendance.read`, which they do not have.
  Fixed with `middleware.RequireAnyPermission`; verified `accountant → 200`.
- The seeder was **not idempotent**. Re-running it reset every demo login to the
  primary campus, and `linkTeacher` then skipped re-alignment because
  `staff.user_id` was already set — a teacher who worked yesterday got 404 today.
- Worse, `linkFamily` **accumulated** links instead of replacing them. After two
  runs one student login mapped to two unrelated students, and `own` scope
  returned both. A demo annoyance here; a privacy breach in production. Links are
  now cleared before being re-established, verified idempotent over three runs.

### 11.2 `school-erp-frontend/` — Turborepo, npm workspaces

```
apps/web       Next.js 15 App Router, React 19, Tailwind v4, TanStack Query
apps/mobile    Expo SDK 57 (React 19.2.3 / RN 0.86.0), expo-router, one role-aware app
packages/types       wire types mirroring Go DTOs + PermissionCode union + can()/canAtScope()
packages/api-client  ApiClient (transport, auth, refresh-and-replay, timeouts), ApiError, endpoints
```

**Web screens:** `/login` · `/dashboard` · `/branches` · `/students` (roster +
admission form) · `/classes` (also the session-setup screen) · `/staff` ·
`/imports` (wizard: pick entity → template → upload → review → commit) ·
`/attendance` (register) · `/attendance/report` · `/calendar` · `/notices`,
plus a polled notification bell in the app shell.

Two R2 frontend decisions worth not re-arguing:
- The register **holds marks locally until Save**. Per-tap saving demos better
  and behaves worse: a mistap is already written, and a flaky staffroom
  connection leaves half a register committed.
- Unmarked students are shown as unmarked and **never defaulted to absent**.
  "Nobody opened the app" and "the class was absent" are different facts.
**BFF routes:** `/api/auth/login` · `/api/auth/refresh` · `/api/auth/logout`
**Mobile screens:** `login` · `(tabs)/index`, role-filtered tab set

Screens never call `fetch` directly — the sole exception is the import upload,
which is multipart and so bypasses the JSON client; it takes the token as an
argument rather than reaching for it. New API calls go in
`packages/api-client/src/endpoints.ts` first.

**Auth model differs by platform, deliberately:**

| | Access token | Refresh token | Refresh path |
|---|---|---|---|
| web | React memory (never localStorage) | **httpOnly `erp_rt` cookie** | Next BFF route → Go |
| mobile | memory + keychain | OS keychain (`expo-secure-store`) | direct to Go |

Web's refresh token is unreadable by JS, so XSS cannot lift a 30-day session.
Mobile has no httpOnly equivalent, so the keychain is the boundary. `ApiClient`
accepts a `refreshHandler` override — the one seam serving both models.

**⚠️ Single-flight refresh is load-bearing, not an optimisation.** The backend
revokes an entire token family on replay. A dashboard firing six queries on mount
with an expired token would send six refreshes; five present a token the first
already rotated; the backend correctly reads that as theft and signs the user out.
The in-flight promise in `packages/api-client/src/client.ts` collapses them to one.
**Rotating refresh + reuse detection is unusable on a data-dense admin screen
without this.**

**⚠️ UI gates on permissions, never on role.** Schools edit roles at runtime, so
`role === 'accountant'` goes stale the first time a school clones a role. See
`apps/web/src/lib/nav.ts`. **UI gating is convenience; the API gate is the security
boundary** — every route is re-checked server-side.

**Verified:** `tsc --noEmit` clean × 4 workspaces · `next build` succeeds (10 routes).
**NOT verified:** never run against the live Go API. The wire contract is
hand-maintained (TS types mirror Go DTOs) and unverified at runtime.

**Known gotchas:**
- Never hand-pin `react` or `react-native` in `apps/mobile` — always let
  `npx expo install` resolve the matrix. A hand-pinned React 18 (Expo) against
  React 19 (Next) produced duplicate React copies and a `useContext of null`
  prerender failure. Recurs on every Expo SDK bump.
- **`QueryExecModeExec` has three known consequences**, all encountered in R1.
  Because there is no statement description, pgx cannot infer parameter types:
  a `[]uuid.UUID` fails client-side with `OID 0` (pass `[]string` and cast
  `::uuid[]`); a `[]byte` bound to `jsonb` is encoded as bytea and rejected as
  invalid JSON (pass a `string` and cast `::jsonb`); adding a cast to the SQL
  does not help, because the failure is at encode time before the query is sent.
  Expect this class of bug whenever a new parameter type is introduced.
- Never discard a DB error inside the request transaction (`_ = repo.Something()`).
  It poisons the transaction and the failure resurfaces somewhere unrelated as
  `current transaction is aborted`, with the real cause gone.
- A literal UTF-8 BOM in Go source is a compile error; write `string(rune(0xFEFF))`.

### 11.3 R3 in progress — what has landed so far

R3 is being built in stages. This section is updated as each one lands, so the
document never claims more than the code does.

| Stage | What | State |
|---|---|---|
| 0 | CI workflow + the turbo breakage that made it necessary | ✅ landed |
| 1a | Per-tenant login identifiers + optional `school_code` | ✅ landed |
| 1b | Auto-provision logins at admission and staff creation | ✅ landed |
| 1c | Backfill command for already-admitted people | ✅ landed |
| 2 | Ledger core (schema + posting service + tests) | ✅ landed |
| 3 | Fee heads, terms, structures, assignment, concessions | ✅ landed (backend + screens) |
| 4 | Collection, receipts, passbook | pending |
| 5 | Online payment + idempotent gateway webhook | pending |
| 6 | Parent surfaces (web + mobile), docs regenerated | pending |

**Stage 0 — CI (`.github/workflows/ci.yml`, first CI in the project's life).**

The frontend's root scripts were dead before this: `turbo` floated from the
declared `^2.3.3` to 2.10.7, which requires a `packageManager` field the repo
never had, so `typecheck`, `build`, `lint` and `dev` all failed before running
anything. Adding CI first would have produced a green pipeline that executed no
frontend checks at all. Prettier had the same shape of problem — never declared,
so `npx prettier` resolved an arbitrary version; it is now pinned with
`format` / `format:check` scripts and a `.prettierignore`.

CI runs Go build/vet/test and frontend ci/format/typecheck/build. Two deliberate
inclusions: `go mod tidy` + `git diff --exit-code`, which catches an import that
builds locally off a warm module cache and fails on a clean checkout; and
`npm ci` rather than `npm install`, which fails on lockfile drift instead of
silently repairing it.

> ⚠️ **`next lint` is deliberately not in CI.** ESLint was never configured, so
> `npm run lint` drops into an interactive prompt and hangs. Wiring it up means
> linting all of R0–R2 and belongs in its own pass.

**Stage 1a — identifiers are per-school, not per-platform**
(`control/000006_identifiers_per_tenant`).

`control.users` enforced globally unique email/phone, which made an ordinary case
unrepresentable: a parent with one child at each of two schools cannot have the
same phone on both records. Stage 1b provisions a login for every guardian at
admission, so the first sibling pair across two schools would have hit a unique
violation on an INSERT nobody could see.

- `UNIQUE (tenant_id, email)` and `(tenant_id, phone)`, both **`NULLS NOT
  DISTINCT`** — platform admins have `tenant_id IS NULL`, and under Postgres'
  default every NULL is distinct, so a plain index would have accepted two
  platform admins sharing an address.
- `school_code` on login is **optional and not on the sign-in form**. The server
  resolves the school from the password alone and returns `school_code_required`
  (409, with the school list in the envelope's `data`) only when it genuinely
  cannot. A parent with one child answers nothing extra.
- An unknown school code returns the same generic `invalid_credentials` as a
  wrong one, or login becomes a directory of every school on the platform.
- `selectLogin` (`internal/modules/auth/select.go`) is pure and separately
  tested — 11 cases. Locked/suspended accounts are excluded *before* bcrypt; a
  locked account at school A must not block signing in to school B; ambiguity is
  only ever reported after a password verifies.
- `httpx.APIError` gained a `Data` field so an error can carry a machine-readable
  payload in the envelope's usual `data` slot — no new response shape to model.

### The constraint that shapes Stage 1b

**A tenant transaction cannot write `control.users`.** For a Bridge or Silo tier
school the tenant pool is a *different database*, so `control` is not merely on a
different search_path — it is unreachable. Even at Pool tier the control pool is
a different connection from the request's tenant transaction, so there is no
shared transaction to enlist in.

So login provisioning **cannot be atomic with admission**, and pretending
otherwise would produce a student with no login and no record of the failure.
It is therefore a retryable worker job, which is the same conclusion R2 reached
for notifications: write the intent, commit, then let the worker converge. The
job must be idempotent — skip when `user_id` is already set — because it will be
retried.

**Stages 1b + 1c — logins are actually created**
(`tenant/000009_login_provisioning`, `internal/modules/identity`, `cmd/backfill`).

`cmd/seed` is no longer the only thing in the codebase that sets `user_id`.

- `login_provisioning` is a queue in the tenant schema, written **in the same
  transaction as the admission** — that intent is the part that can be atomic.
  Unique on `(subject_type, subject_id)`, so a re-submitted admission, a retried
  job and a re-run backfill all collapse onto one row.
- The worker holds both halves: the tenant `Tx` for the queue and the subject
  tables, and the **control pool** for `control.users`. Nothing else in the
  codebase legitimately holds both, and it only does so because a login and the
  student it belongs to are not in the same database.
- Ordering: create `control.users` → link the tenant row → mark provisioned. If
  the link fails the login is **deleted**, because an orphan would hold a phone
  number hostage against the per-tenant unique index for a person who does not
  exist.
- Four terminal states, all visible in one table: `provisioned`, `skipped` (no
  phone or email on record), `conflict` (the identifier already belongs to
  someone else at this school), and pending-with-attempts-exhausted. `skipped`
  and `conflict` are never retried — both need a human, and retrying them would
  burn attempts and hide the worklist.
- **Only the primary guardian** gets a login. One per family, not one per adult
  on file.
- Students are queued too, but a young child has no phone or email on record and
  is therefore `skipped` automatically. The filter is the data, not an age rule
  we would have to keep in step with each school's policy.
- Passwords are 14 characters from `crypto/rand`, over an alphabet with
  `0O1lI5S8B` removed — these get read aloud to parents over the phone.
- Delivery reuses the R2 outbox, deduped on the provisioning row so a retry
  cannot send a second welcome carrying a stale password.
- `cmd/backfill -logins -all` queues everyone who predates this stage.
  `-dry-run` runs the INSERT and rolls back, which is the only way to get a true
  count. It only *queues*; the worker does the provisioning, so there is one code
  path for "create a login" rather than a second one that drifts.
- Latency: the api enqueues `identity:provision` after commit (unique for a
  minute, so admitting a class of forty triggers one drain). `identity:tick`
  every ten minutes is the safety net for an enqueue that never reached Redis.

> ⚠️ **Bug this caught, and only end-to-end testing could have.** Logins were
> created with `status = 'invited'` — the value the schema's CHECK constraint has
> always allowed for exactly this — but `Login` accepted only `'active'`. Every
> account the system created for itself was unusable, and the holder was told
> their account was **suspended**. `canSignIn` now admits `'invited'`, and
> changing the password promotes the row to `'active'`. It compiled, the unit
> tests passed, and the feature was completely broken.

Verified end to end against the live stack: admit → queue rows → worker
provisions the guardian and skips the contactless student → welcome message
carries a one-time password → parent signs in with it → changes it → row becomes
`active` → parent sees **only their own child** (`own` scope resolving through
`guardians.user_id`, which is the thing three phases were blocked on) → the
one-time password is rejected. Backfill, re-run idempotency (0 new rows, no
duplicate links) and the conflict path were each checked separately, and
`cmd/seed` plus all seven demo logins still work.

**Stage 2 — the double-entry ledger** (`tenant/000010_ledger`,
`internal/modules/ledger`). No HTTP surface yet; it is the substrate the fee
modules post through, and permissions land with the endpoints in stage 4.

Three tables: `ledger_accounts` (chart of accounts, school-wide — "Fee Income"
is one account and *which branch earned it* is a property of the posting),
`ledger_transactions` (the header, so "balanced" has something to be a property
of), and `ledger_entries` (the lines).

**Every invariant is in the database, not in Go.** Application code can be
bypassed by a migration, a fix-up script, a future module, or a person with psql
at 2am during a fee deadline. A ledger that only balances when the Go layer is
involved does not balance.

| # | Invariant | Mechanism |
|---|---|---|
| 1 | Every transaction balances | `CONSTRAINT TRIGGER … DEFERRABLE INITIALLY DEFERRED`, fired at COMMIT |
| 2 | At least two lines | same trigger — one line is value appearing from nowhere |
| 3 | No UPDATE, no DELETE | `BEFORE UPDATE OR DELETE` trigger |
| 4 | No TRUNCATE | `BEFORE TRUNCATE` statement trigger |
| 5 | Exactly one side per line | CHECK constraint |
| 6 | No negative amounts | CHECK constraint |
| 7 | Line branch/date match the header | `BEFORE INSERT` trigger overwrites them |
| 8 | A transaction is reversed at most once | partial unique index on `reverses_id` |

The balance trigger **must** be deferred: the lines of a balanced transaction are
inserted one at a time, so after the first one the transaction is necessarily
unbalanced. Checking per statement would make posting impossible.

> **Invariant 4 was found by trying to clean up test rows.** Append-only worked,
> so `DELETE` was refused — then `TRUNCATE` succeeded, because `TRUNCATE` is not
> a `DELETE` and never fires a row-level trigger. Revoking the privilege is the
> other half of the answer, but a statement-level trigger is the half that
> travels with the schema.

**Money is `Money`, an int64 of paise** (`internal/modules/ledger/money.go`).
`float64` cannot represent 0.1, so ₹0.10 + ₹0.20 is not ₹0.30. It crosses the
database boundary as **text** (`numeric(14,2)::text`, and `$n::numeric` on the
way in) rather than as a driver-decoded float, and the JSON boundary as a
**string**, because JavaScript numbers are float64 and would reintroduce the
error in the browser after all the care taken in Go. Parsing rejects more than
two decimal places rather than rounding — silently turning ₹10.005 into ₹10.01
is how a total stops matching the sum of its lines.

Corrections are **reversing transactions**, never edits, and are dated today
rather than back-dated: a correction made in August to a July mistake happened in
August, and back-dating would silently change a period already reported on.

Concessions post to an **expense** account rather than reducing the invoice.
Netting them off hides what the school gave away, which is exactly the number a
principal wants at year end.

**29 tests** across money, posting validation and account signing — including
that a one-paisa imbalance is rejected as hard as a one-lakh one, and that a
hundred instalments of ₹333.33 total exactly ₹33,333.00. All eight database
invariants were then attacked directly in psql, since Go tests cannot prove them.

### Two bugs reported from actually using the app

Both had been there since R1/R2 and were found by clicking around, not by any
check in this repo. Worth recording because both are shapes that will recur.

**1. A school's own `super_admin` could not create anything.** Creating a class,
publishing a notice, adding staff or declaring a holiday all answered
`branch_id is required for school-wide users`.

`super_admin` holds `school` scope, so `httpx.BranchFilter` returns nil, and all
four modules had independently grown the same "then the caller must name a
branch" fallback — while the web forms have no branch field, because almost every
school has one campus. The demo `admin` login has `branch` scope, which is
exactly why it was never noticed.

Now one `httpx.ResolveWriteBranch` shared by all four: a branch user's own branch
still wins and any `branch_id` they sent is still ignored rather than trusted, a
school-wide user may still name one, and a school with exactly one active branch
is simply not asked. More than one branch still errors — but says so.

> A rule about who may write where should not be something four files agree on by
> coincidence. Three of those copies would have had to be found and fixed
> individually; that is how they drift.

**2. Import templates and error reports 401'd.** They were `<a href>` links
straight to the API. The access token lives in memory — deliberately, so a script
injection cannot read a long-lived credential — so a link navigation carries no
`Authorization` header and the API correctly refuses it. Nothing was broken
server-side; the download simply could never have worked.

Fixed with `ApiClient.download()`, which reuses the same refresh-and-replay the
JSON path has, plus a `saveFile` helper. `saveFile` is exported from
`@erp/api-client/save-file` and **deliberately not from the barrel**: it touches
`document`, and the Expo app imports the barrel, so re-exporting it broke the
mobile typecheck with `Cannot find name 'document'`. Any future browser-only
helper in that package needs the same treatment.

> Also worth noting: the first fix attempt used `MIN(id)` on a uuid column.
> Postgres has no `min(uuid)`, so it returned a clean 500 rather than the
> intended behaviour. It compiled. Running it is what caught it — and the
> replacement picks the *primary* branch rather than an arbitrary one.

---

## 11.4 Standing design rule: configurable per school and per branch

**Every module from R3 onward must be shaped by the school, as data, without a
migration or a deploy.** This is a product requirement, not a style preference:
these schools differ from each other in exactly the ways a hard-coded list gets
wrong, and a change that needs us is a change the school cannot make.

Concretely, for anything new:

- Anything a school might want different — names, categories, rates, methods,
  numbering formats, policies — is a **row in a table**. Never a Go constant, a
  Postgres `enum` type, or a `CHECK` list a school cannot edit.
- Config resolves **per branch with a school-wide fallback**: `branch_id NULL` is
  the default, a row with a branch overrides it. Two campuses of one school must
  be able to disagree.
- Prefer `text` + `CHECK` over an `enum` type — adding a value later is an
  `ALTER`, not a type rebuild that locks the table.
- Seed sensible defaults so no screen has to handle "not configured yet", but
  make every seeded row editable or deactivatable. Rows the code addresses **by
  code** are `is_system` and protected by a trigger: renaming is allowed, changing
  the code or type is not.
- **Cross-school isolation needs no new checks.** Every request runs inside a
  transaction pinned to one school's schema, so another school's rows are not
  merely forbidden, they are invisible to the query. Cross-*branch* features
  within one school — copying a fee structure between campuses — are legitimate
  and should be offered.

Before finishing a module, ask: *what would a school want different here, and can
they change it without us?*

### 11.5 Stage 3 — fees as configuration

`tenant/000011_fees`, `000012_seed_role_permissions_r3`,
`000013_fee_configurability`, `control/000007_seed_permissions_r3`,
`internal/modules/fees`. **19 API routes.**

Four tables model the plan; nothing here writes to the ledger. That is stage 4.
The separation matters because a school edits next year's structure in March, and
that must not retroactively change what anyone has already been billed.

- **`fee_heads`** — what a school charges for. A table, so a school adds "Smart
  Class Fee" itself. Each carries the income account it posts to, so a school can
  route transport income to its own account. A **refundable** head (caution
  deposit) is forced to the liability account: money held is not money earned,
  and booking deposits as income is a mistake a dropdown should not allow.
- **`fee_terms`** — when money is due, per session, any number of them. Term,
  quarter or month are the same shape with a different count.
- **`fee_structures` + items** — a *named plan* per branch and class: "Class IX
  Regular", "Class IX RTE", "Staff Ward". A class does not have one fee. Items
  are `(head × term × amount)`, which is what lets "tuition every term" and
  "admission once, in Term 1" share one table.
- **`fee_assignments`** — keyed on the **enrolment**, not the student, so last
  year's bill stays answerable after a promotion and a mid-year transfer cannot
  rewrite it. One structure per enrolment: a child on two plans has an ambiguous
  bill, and nobody should have to resolve that at a fee counter.
- **`fee_concessions`** — its own row, never a smaller amount on the assignment,
  because "what did this school give away this year, and to whom" is a question
  the owner asks every year and a netted-down figure cannot answer.

**Publishing freezes a structure.** Once published its amounts cannot be edited —
changing them would silently disagree with invoices already raised. Changing a
published fee means a new structure and a re-assignment.

**Copying** (`POST /fees/structures/:id/copy`) clones into another branch of the
same school, another session, or both, with an optional `adjust_percent` — one
campus designs the plan and the others start from it, and April rollover is
"copy last year +10%". Terms are matched by **sequence** across sessions, and a
missing target term is refused rather than silently dropped, since a structure
missing Term 3 under-bills every student on it.

**Concession arithmetic** (`demand.go`, pure and separately tested) has two rules
that are easy to get wrong:

- A **percentage** applies to each matching line independently.
- A **flat amount** applies **once** to the total of the lines it matches, then is
  spread across them in proportion. Applying ₹1,000 to each of three terms gives
  away ₹3,000, which is not what anyone at the counter meant.

The spread uses **largest-remainder allocation**, so the parts always sum to the
whole. The naive `total × w / sum` loses paise to truncation, and a school out by
a paisa on every bill stops trusting the system. Verified live: a 10% + ₹1,000
concession on ₹27,000 produced 2329.63 + 685.19 + 685.18 = **exactly** 3700.00.

Concessions stack against the **gross**, never against each other's result, and
are capped so a bill can never go negative.

**Stage 3b — configurability** (`000013`), applying §11.4:

- ⚠️ **`settings` could not be per branch at all.** It was declared with `key` as
  the sole PRIMARY KEY while also carrying `branch_id`, so two branches could
  never hold the same setting — the second INSERT collided with the first and a
  chain's campuses were silently forced onto one shared value. Now
  `UNIQUE NULLS NOT DISTINCT (key, branch_id)`. Every per-branch preference from
  here on depended on fixing this first.
- **`payment_modes` is a table**, not a CHECK list: code, name, the ledger account
  it lands in, whether it needs a reference number, whether it is settled online,
  optionally scoped to one branch. A school adds "Paytm QR — Kanke" pointing at
  its own bank account without anyone touching Go.
- **`fee_settings` per branch** — receipt numbering as a **format string**
  (`{PREFIX}/{SESSION}/{SEQ}`) rather than a hard-coded pattern, late-fee mode and
  cap, whether part payment is allowed, whether terms may be paid out of order.
  Schools differ sharply on the last two and both answers are legitimate.
- **System ledger accounts are protected by a trigger**: rename freely, but the
  code and type Go posts against cannot change, and they cannot be deleted.

**RBAC**: four fee permissions, not one. The accountant collects but does not
design the structure and does not decide who gets a discount; `fee.waive` is
giving away the school's money and is never implied. `ledger.post` is withheld
from the accountant deliberately — a free journal entry moves money between any
two accounts with no receipt. Teachers and librarians get nothing: a teacher who
can see which families are behind on fees is a pastoral problem, not a feature.

Verified live end to end: 3 terms → a ₹27,000 structure → assignment → two
concessions → correct demand → publish → edit refused → double-publish refused →
copy to a second branch at +10% = ₹29,700 → parent sees their own child's dues,
gets **404** on another child, and a teacher gets **403**.

### Stage 3 screens — and the dynamic-options rule on the client

`/fees` (structures · terms · heads) and `/fees/[id]` (lines, publish, copy),
plus one `NAV` entry. **25 API routes** in the module now.

**`<BranchSelect>` closes the follow-up above.** With one branch the server
resolves the write itself, so the component renders **nothing at all**; it only
appears once the school genuinely has a choice to make. Rendering it always would
put a mandatory one-option dropdown in front of most schools; omitting it is what
produced `branch_id is required for school-wide users`. It lives in
`components/branch-select.tsx` and every module that writes should use it.

**§11.4 applies to the client too — a hard-coded `<option>` list is the same bug
as a Go constant.** So the configuration a school edits is fetched, never baked
into a component:

| Rendered from the API | Never hard-coded |
|---|---|
| Fee heads, terms, classes, branches | — |
| Payment modes (`GET /fees/payment-modes`) | which methods exist, which need a reference, which are online |
| Fee policy (`GET /fees/settings`) | receipt format, late-fee mode, part payment, out-of-order |

A payment mode also carries **the ledger account it lands in**, so a school adding
"Paytm QR — Kanke" pointing at its own bank account needs no deploy. `{SEQ}` is
required in a receipt format, since without it every receipt would carry the same
number.

An audit of the existing screens found the remaining hard-coded `<option>` lists
are all **structural** rather than per-school — gender, attendance status, import
entity, notice audience. Those are closed unions on purpose: backend logic
branches on them, so they are not configuration. `NoticeCategory` is the one
worth revisiting if a school asks.

**Money crosses the wire as a string**, and `packages/types/src/fees.ts` exports
`toPaise` / `fromPaise` / `formatMoney` (Indian digit grouping, which is not
en-US). Parsing an amount into a JS number would reintroduce float64 error after
all the care taken in Go.

> ⚠️ **Rule broken and fixed in the next commit.** The six R3 permission codes
> went into `control/000007` but *not* into the `PermissionCode` union, which
> §13 requires in the same commit. The UI cannot gate on a permission it does not
> know about, so `can('fee.read')` would have been a type error the moment a
> screen used it. Caught by writing the screen.

Verified live: a school added its own payment mode (`PAYTM_QR` → account 1010),
changed its receipt format to `{PREFIX}/RNC/{SESSION}/{SEQ}` and its late-fee
policy to ₹50/day capped at ₹2,000 — all through the API, no code change — and a
format missing `{SEQ}` was refused.

---

### Stage 4 — invoicing, collection, receipts and passbook

Stage 3 answered *what does this child owe* as data. Stage 4 makes it money:
`tenant/000014_fee_collection.up.sql` plus `collect*.go` in the fees module.

**Everything posts through `ledger.Service.Post`.** Nothing writes
`ledger_entries`, and nothing edits a posting afterwards — a correction is a
cancellation that posts a reversal, so the mistake and its fix both stay on a
record a parent may already hold a printout of. This is the wiring that finally
makes the R2 ledger load-bearing: `cmd/api/main.go` now constructs
`ledger.NewService(...)` and hands it to fees via `WithLedger`.

**The two postings.** An invoice books what is owed and, separately, what the
school chose to give away:

```
DR  1100 Fee Receivable    net          DR  <mode account>   amount
DR  5000 Fee Concession    concession       CR 1100 Receivable  allocated
    CR 4000 / 2100 …       gross            CR 2000 In Advance  advance
```

Concession is a **debit to an expense account**, not a smaller credit to income,
because "what did this school give away this year, and to whom" is a question the
owner asks every year and a netted-down income figure cannot answer. Verified
live on a ₹17,000 bill: receivable 14,670.37 + concession 2,329.63 = income
15,000.00 + security deposit 2,000.00, and the ₹2,000 caution deposit credited
**2100, never income** — a refundable head is money held, not earned.

The **advance** line is the other half of that discipline. An unallocated
remainder is a liability with cash attached, not revenue; without it a school
reads next March's prepayments as this year's income.

**Six invariants the database enforces, not Go** (app code can be bypassed by a
script or a psql session at 11pm):

| Guard | What it refuses |
|---|---|
| `fee_invoices_live_uniq` (partial) | a second live invoice for the same (assignment, term) — this *is* the idempotency |
| `fee_alloc_not_over_trg` (deferred constraint trigger) | allocating more to an invoice than it is for |
| `fee_*_no_delete` | deleting a receipt, invoice or allocation |
| `fee_*_no_truncate` | the TRUNCATE that bypasses `BEFORE DELETE` — the stage-2 lesson, applied |
| `fee_invoices_net_chk` | `net <> gross - concession` |
| `fee_payments_receipt_uniq` | a duplicate receipt number **within a branch** |

Proved by bypassing the API entirely: `DELETE FROM fee_payments` and
`TRUNCATE` were both refused, and a hand-written over-allocation raised
*"invoice … would be over-paid: allocated 999999.00, invoice is for 4314.81"*.

**Generation is idempotent and dry-runnable.** `POST /fees/invoices/generate`
scopes down from branch → class → section → one student. A second run over the
same scope reports `skipped`, not a double bill. A student on an **unpublished**
structure is refused individually and named in the response, so one draft plan
cannot block a school's April billing.

**Receipt numbers come from the branch's own format**, consumed atomically:

```sql
UPDATE fee_settings SET receipt_next_seq = receipt_next_seq + 1
 WHERE branch_id = $1 RETURNING receipt_next_seq - 1
```

The row lock serialises two clerks collecting in the same instant. A
SELECT-then-UPDATE would hand both receipt 42 and fail the second *after* the
parent had paid.

**Allocation is pure and tested** (`collect.go`, 26 tests). Oldest instalment
first — not a preference but the only rule that keeps a dues report meaningful —
with explicit allocation available for "this is for the bus, not the tuition".
Both paths are bounded by the same two policy switches, or the policy would apply
to the easy path and be bypassable on the hard one.

**The passbook is a query over `ledger_entries`**, not a merge of invoices and
receipts. That is the point of the ledger: passbook, dues register and Money Map
are three views of one table, so they cannot disagree. If a future module moves
money without posting, it is *missing* from the passbook — and that absence is
the bug, rather than a reconciliation task.

> ⚠️ **Bug found by verifying, not by testing: two clocks.** The receipt row
> dated itself with Postgres `current_date` (container, UTC) while the ledger
> dated itself with Go's `time.Now()` (host, IST). A receipt came out dated 31
> July with its ledger entry on 1 August — at a month end, money filed in a month
> its own document disagrees with. `ledger.CreateTransaction` now falls back to
> `COALESCE($2::date, current_date)`, and `CreateInvoice`/`CreatePayment` return
> the date the row actually got so the posting carries the same one. **One
> clock.** Unit tests could never have caught this; only running it against a
> containerised Postgres from an IST host did.

**Screens** (each shipped with its `NAV` entry, per §13): `/fees/collect`,
`/fees/dues`, `/fees/receipts/[id]`, `/fees/passbook/[id]`. §11.4 holds — the
counter form is built from `payment_modes` (the reference field appears only when
that mode says it needs one, online modes are hidden because a webhook settles
them) and from the account's own `allow_part_payment` / `allow_out_of_order`.

**Verified end to end against the running stack**, then cleaned up:

| Check | Result |
|---|---|
| dry run → real → repeat | `issued:1` → `issued:1` → `skipped:1` |
| concession spread | 1370.37 + 274.07 + 685.19 = 2329.63, exact |
| overpayment | ₹12,000 → allocated 9,670.37 + advance 2,329.63 |
| part payment when disallowed | refused, naming the term *and* the amount needed |
| out-of-order when disallowed | *"an earlier instalment is still outstanding: Term 1 is unpaid"* |
| cancel receipt | reversal posted, invoice outstanding again, second cancel 409 |
| late fee, 112 days × ₹50, cap ₹2,000 | ₹2,000 (capped); Term 2 at 21 days → ₹1,050 |
| accountant | can collect, **cannot** raise invoices (403) |
| parent | own child only; another student **404, not 403** |

---

### Stage 5 — online payment, and the webhook that has no token

`tenant/000015_online_payment.up.sql` plus `internal/modules/payments/`.

**Settlement is not reimplemented.** A verified webhook ends by calling
`fees.Collect` — the same function the counter uses — so an online receipt is
numbered from the branch's own format, allocated oldest-first, checked against
the same policy switches, posted to the ledger and cancellable exactly like a
cash one. A second settlement path would be a second set of rules to keep in
step, and they would drift the first time one was changed. The dependency runs
one way through a one-method `Collector` interface: fees knows nothing about
gateways.

**Two things are genuinely different about a webhook**, and everything else
follows from them:

1. **Nobody is authenticated.** There is no token to read a tenant off. The
   school is named in the URL — `/api/v1/webhooks/payments/:provider/:school` —
   because that is what a gateway dashboard is configured with. The slug is *not*
   treated as proof: it selects whose secrets to check, and an HMAC against **that
   school's own** webhook secret decides. `ResolveBySlug` was added to the tenant
   resolver for this one caller, and the route opens its own tenant transaction
   because the auth middleware chain starts from an actor that does not exist here.
2. **The same event arrives more than once.** Every gateway retries on a slow
   response and several deliver at-least-once by design.

**Idempotency is two keys, not one**, because there are two distinct duplications:

| Duplication | Key | Where |
|---|---|---|
| the same event redelivered | `UNIQUE (provider, event_id)` | `payment_webhook_events` |
| two *different* events about one payment | `provider:payment_id` | `fee_payments.idempotency_key` |

Both are unique indexes rather than check-then-insert, because two deliveries can
land on two API replicas in the same instant and no amount of application-side
checking resolves that race.

**Adding a gateway is a Go file, not a migration.** `Provider` is an interface
with a registry; `provider` is `text` with no CHECK, so a school naming one this
build has not implemented gets *"This build does not support "cashfree".
Supported: manual, razorpay"* rather than a constraint violation. Razorpay is
implemented (HMAC-SHA256 over the raw body, `X-Razorpay-Signature`) and `manual`
is a real implementation, not a test double — it is for schools on a bank's
hosted page, and it verifies and refuses exactly like the others. There is no
"skip verification in development" flag, because that is precisely the kind of
flag that reaches production.

**Design notes worth keeping:**

- **Verify before parsing.** The signature covers raw bytes; parsing first means
  acting on numbers an attacker chose. The handler reads `io.LimitReader` raw
  body, never a bound struct — re-serialising reorders JSON keys and invalidates
  the signature.
- **`hmac.Equal`, not `==`.** An early-returning comparison leaks, by timing, how
  much of a guessed signature was right. This is a public unauthenticated
  endpoint; it is the one that gets probed.
- **Almost everything answers 200.** A bad signature, an unknown order, an event
  type we ignore — all recorded and acknowledged. A gateway retrying forever on
  something we will never accept is a self-inflicted outage. Only a genuine
  failure returns 500, and the rollback discards the event row so the retry is
  not mistaken for a duplicate.
- **Rejected deliveries are recorded.** `payment_webhook_events` is append-only
  and keeps refusals, because "the gateway says it delivered and we have no
  payment" is answerable nowhere else. Two forged deliveries with identical
  bodies collapse to one row by design — same evidence.
- **The order is written before the parent leaves.** A webhook for a payment we
  had never heard of is unattributable, and that is the message that arrives at
  2am. With the row present, an unknown order is a fact worth alerting on.
- **Secrets are never selected into the read model.** `gatewayCols` returns
  `key_secret <> ''` as `has_secret`, not the value. There is no response field
  to leak even if someone later adds one.
- **A gateway cannot be switched on without a webhook secret** — that would be a
  public endpoint that cannot tell a real payment from a forged one.
- **A partial capture is honoured**, not the amount asked for: billing the
  intended figure would credit money nobody received. It also drops any
  pre-chosen allocation, since a split against the full amount no longer adds up.

`APP_PUBLIC_URL` was added to config, and the webhook URL is generated for the
school rather than left to an admin — a typo in the slug produces a signature
failure that is very hard to diagnose from a gateway's end.

**Verified end to end against the running stack, then cleaned up:**

| Check | Result |
|---|---|
| no signature / wrong signature / tampered body | `invalid_signature` ×3 |
| unknown school slug | `ignored` — same shape as a refusal, so customers cannot be enumerated |
| genuine delivery | `settled`, receipt `RCP/2026-27/00001` |
| same event ×2 more | `duplicate`, **still one receipt** |
| different event, same `payment_id` | `already_settled`, returns the original receipt |
| ledger | DR 1010 Bank 14,670.37 / CR 1100 Receivable 14,670.37 |
| unknown order | `unmatched_order`, logged `failed` for someone to look at |
| `refund.created` | `ignored` |
| provider with no gateway | `not_configured` |
| provider not in this build | `unsupported_provider` |
| activating with no webhook secret | refused |
| **school A's signed payload replayed at school B's URL** | **`invalid_signature`, nothing written in B** |

That last row is the one that matters: the slug in the URL grants nothing.

**Screen:** `/fees/online` (gateway setup + the callback log), with its `NAV`
entry. The provider dropdown is fetched, so a gateway added in Go appears with no
client release.

> **Not verified, and honestly flagged.** Razorpay's *signature and parsing* are
> unit-tested against payloads in their documented shape, but no delivery from
> Razorpay's actual servers has been seen — that needs merchant credentials this
> project does not have. The end-to-end run above used the `manual` provider,
> which exercises the identical path: same verification, same registry, same
> settlement, same idempotency. What is untested is only whether Razorpay's live
> payload matches its documentation.


---

### Stage 6 — parent surfaces, and a leak the demo was hiding

#### The bug: BranchFilter does not confine 'own' scope

Building the parent screens surfaced a real defect in stage 4's own work.

`/fees/dues` and `/fees/daybook` applied `httpx.BranchFilter` and nothing else.
That *reads* as correctly scoped — but a parent holds `fee.read` at `own`, and
for an `own` actor `BranchFilter` returns **their branch, not nothing**. So the
dues register happily returned every family in the school, with guardian phone
numbers attached, to any parent who called it.

It was invisible in the demo because only one family had dues. That is the worst
possible combination: silent in development, wide open in production.

The fix is `httpx.DenyOwnScope(actor, code)`, called by any listing that crosses
students. Per-student endpoints are untouched — they narrow with each module's
own `own` join, because "own" means a different join in every module.

```go
// Dues is a staff report: it crosses every family in a branch and carries
// guardian phone numbers.
if err := httpx.DenyOwnScope(actor, "fee.read"); err != nil { return nil, err }
```

`internal/httpx/scope_test.go` is new and exists for this: seven tests, the first
of which asserts the *trap itself* — that `BranchFilter` returns a branch for an
`own` actor — so the next person to write a register sees why a second check is
needed. A nil actor fails closed, inheriting `IsOwnScope`'s existing choice.

Verified after the fix: parent and student get **403** on `/fees/dues` and
`/fees/daybook`; the accountant's register still works; the parent's own
`/fees/students/:id/account` still works.

> **Worth generalising.** Attendance had already handled this correctly
> (`IsOwnScope` checks in its service); fees did not. Any future module with a
> cross-student listing needs `DenyOwnScope` — permission alone is not scope.

#### Navigation now reads scope, not just possession

The same mistake existed in the sidebar: `visibleNav` asked "does this user hold
`fee.read`?", which is true for a parent, so the whole-school dues register was
listed in their menu. `NavItem` gained `staffOnly` (matched at `branch` scope or
wider) and `ownOnly`, and `visibleNav` now takes the `PermissionSet` rather than
a `can()` predicate. `canAtScope` already existed in `packages/types` and had
simply never been used.

**Mobile had a worse version of it.** Tabs were keyed on `role_key` through a
hard-coded `TABS_BY_ROLE` map — exactly what `lib/nav.ts` warns against on the
web, since roles are editable per school. A school cloning "Accountant" into
"Fee Clerk" would have produced a login with no tabs but Home. Tabs are now
chosen by permission and scope from the session, which already carried both.

#### The screens

| Surface | What it answers |
|---|---|
| `/my/fees` (web) | what do I owe, per child, and pay it |
| `(tabs)/fees` (mobile) | the same, read-only, phone-shaped |

Deliberately separate screens from `/fees/dues`, not filtered versions of it. The
office needs a register across families; a parent needs one question answered.
Same data, same ledger, opposite shape.

`GET /students` is already narrowed to a parent's own children server-side, so
neither screen asks "whose children are these".

The pay button posts to `/payments/orders` and handles the one error it can
reasonably produce — a school with no gateway configured — as *"not offered
here"* rather than as a fault. The checkout panel states plainly that **the
receipt is issued by the webhook, not by the browser returning**, so a parent
whose phone dies on the payment page still gets their receipt. Wiring a specific
gateway SDK is left out on purpose: it needs merchant credentials, and stubbing
one would be untested code pretending to work.

#### The handbooks generate themselves now

`scripts/build-docs.mjs` renders `HANDOFF.md` → `HANDOFF.html` and
`BEGINNER.md` → `BEGINNER.html`, and a **new `docs` CI job runs it with
`--check`**.

This closes the actual problem: `HANDOFF.html` was hand-maintained and had been
stale since R2, so the file a newcomer was most likely to open was the one least
likely to be true. Generating it is only half a fix — the CI check is the half
that keeps it true.

Zero dependencies, on purpose: there is no `package.json` at the repo root, and
adding one plus a lockfile plus an install step to render two documents would
cost more than the ~250-line parser. It handles the Markdown these documents
actually use — headings, fenced code, GFM tables, nested lists, blockquotes,
inline code/bold/italic/links — extracts code spans before escaping so
`` `**not bold**` `` stays literal, and passes anything it does not recognise
through escaped rather than dropping it. Both files also render dark mode and
carry a generated table of contents.

Verified on the real documents: 29 tables, 13 code blocks, 10 blockquotes, 31
lists, no unclosed tags, and **zero** unrendered Markdown outside code blocks.
`--check` was confirmed to fail on a one-character edit and pass after
regenerating.

> Both HTML files carry a "do not edit this file by hand" banner naming the
> generator, since the previous version's problem was that editing it by hand
> looked reasonable.


---

## 11.6 R4 stage 1 — the timetable, and the clashes a database can refuse

`tenant/000016_timetable.up.sql`, `control/000008`, `tenant/000017`, and
`internal/modules/timetable/`.

Timetable comes first in R4 because substitution, exams and the teacher app all
key off "who is teaching what, when". Build any of them on a timetable kept in a
spreadsheet and you get three modules that disagree with the spreadsheet and with
each other.

### The shape of a day is configuration

Per §11.4, none of this is code:

| Concept | Table | Why it is data |
|---|---|---|
| a named day shape | `bell_schedules` | "Regular", "Half Day", "Exam Day" — a junior wing genuinely runs shorter periods than a senior school |
| its periods | `bell_periods` | count, times and names all differ; **breaks are rows**, not gaps |
| the working week | `working_days` | a weekday with no row is not a working day, so five-day, six-day and alternate-Saturday schools are one table rather than three special cases |

`day_of_week` is ISO-8601 (1 = Monday), matching `EXTRACT(ISODOW)`, so a date maps
to its schedule without a lookup table of our own invention. Go's `time.Weekday`
is Sunday=0 — that is the one convention worth converting away from at the
boundary.

**Breaks are rows rather than gaps between rows.** A gap cannot be named, given a
duration, or shown on a timetable, and "when is lunch" is a question parents ask
constantly.

A school gets a seeded 8-period day with an assembly and two breaks, Monday to
Saturday. Every row is editable — a starting point, not a standard.

### The three clashes, refused by the database

```sql
timetable_section_clash  UNIQUE (section_id, day_of_week, period_id)
timetable_teacher_clash  UNIQUE (teacher_id, day_of_week, period_id) WHERE teacher_id IS NOT NULL
timetable_room_clash     UNIQUE (lower(btrim(room)), day_of_week, period_id) WHERE room <> ''
```

Unique indexes rather than service checks, for the same reason the ledger's
balance rule is a trigger: a timetable is edited by several people at once in the
week before term starts, and two concurrent writes that each pass an
application-side check will both commit.

The room index is `lower(btrim(...))` because `"Lab 1"`, `"lab 1"` and `"Lab 1 "`
are the same room to everybody except a database comparing strings. Verified:
inserting `"  lab 1 "` against an existing `"Lab 1"` is refused.

A `BEFORE INSERT OR UPDATE` trigger covers what no index can see — it fills
`branch_id`/`session_id` **from the section** (so a request body cannot place a
lesson in a campus the section is not in), and refuses a lesson in a break, on a
non-working day, or in a period belonging to a different bell schedule from the
one that weekday runs.

`teacher_id` is nullable on purpose: a timetable that cannot be half-built is a
timetable nobody can build.

### What is in Go rather than in SQL

Only the arithmetic the database cannot express. `ValidateSchedule` catches
**overlapping periods** — every row individually valid, the day as a whole
impossible, which is exactly the mistake a person makes typing eleven rows of
times. Touching periods (08:40→08:40) are a handover, not an overlap, and
rejecting them would refuse every schedule ever entered.

`ParseClock` is deliberately strict: `"8.40"`, `"0840"` and `"08:60"` are all
refused rather than coerced. A schedule is typed once a year, and a value that
silently parses to the wrong thing rings a bell at the wrong moment for a term.

29 tests in `validate_test.go`, none of which need Postgres.

### Two destructive edits, refused

`bell_periods` cascades into `timetable_slots`, so rewriting the periods of a
schedule already in use would silently delete a term's timetable — the sort of
thing found on a Monday. Both paths refuse with a count:

> `1 lesson is scheduled against these periods. Changing them would delete those
> lessons — create a new bell schedule instead.`

Same for clearing a weekday that has lessons on it. A school genuinely changing
its bell times mid-year makes a new schedule and moves the week onto it, which
keeps last term's timetable answerable.

### Grid, not rows

`GET /timetable/sections/:id` and `/timetable/me` return a **pivoted wall chart**
— periods down, days across. Assembled server-side because every client would
otherwise reimplement the same pivot and they would disagree about what an empty
cell means: a free period and a break are identical in a list of slots and
completely different on a chart. A break renders as one band across the week; a
free period is an empty cell in a teaching row.

`/timetable/me` resolves the staff row from the login, so the screen a teacher
opens every morning does not ask them for their own staff id.

### Scope

`DenyOwnScope` was applied to `/timetable/load` **from the start** — it crosses
every teacher in a branch. That is the R3 stage 6 lesson landing before the bug
rather than after it.

Parents and students get `timetable.read` at `own`, narrowed by the same
enrolment join every other module uses; an out-of-scope section is a 404, not a
403, so the school's structure cannot be probed. Teachers read the whole branch
grid — they need to find a free room and know who had the class before them.

### Verified end to end, then cleaned up

| Check | Result |
|---|---|
| overlapping periods | *"two periods overlap: P1 and P2"* |
| `"8.00"` | *"times must look like 08:40"* |
| a day of only breaks | *"needs at least one teaching period"* |
| lesson into Lunch / on Sunday | refused, each naming the reason |
| teacher already teaching | `teacher_busy` |
| room busy, `"  LAB 1 "` vs `"Lab 1"` | `room_busy` |
| editing periods under 1 lesson | `schedule_in_use`, with the count |
| section grid | 11 rows × 6 days, `MATH / Rahul Mehta / Lab 1` in Mon P1 |
| teacher load | 1 assigned, 47 free of 48 weekly teaching slots |
| parent → own child's section | 200 |
| parent → another section | **404** |
| parent → `/timetable/load` | **403** |

**Screen:** `/timetable` with its `NAV` entry — class → section cascade (two
sections named "A" are indistinguishable in a flat list), plus *My timetable*.

> **Not built yet, and deliberately not linked.** The bell-schedule editor and
> the slot editor are the next stage. The API for both exists; the screen does
> not, and a link to a page that does not exist is the mistake `lib/nav.ts`
> warns about. Timetable editing is API-only until that lands.


---

## 12. Local development setup

### Already present on this machine
Go 1.26.5 · Node 24.18.0 · npm 11.16.0 · Git 2.37.3 · OpenSSL 1.1.1q (Git Bash) ·
WSL2 (default version 2)

### Must install

| # | Tool | Why | How |
|---|---|---|---|
| 1 | **Docker Desktop for Windows** (WSL2 backend) | **The blocker.** Runs Postgres 17 + Redis + the full compose stack. Nothing has been executed against a real database yet. | docker.com/products/docker-desktop · enable WSL2 integration |
| 2 | **A Postgres client** | Inspecting schemas, verifying per-school isolation | DBeaver (free) or TablePlus, or `psql` from the Postgres 17 Windows installer |

### Strongly recommended

| Tool | Why |
|---|---|
| **Expo Go** app (Android/iOS) | Run the mobile app on a real phone with zero native toolchain |
| VS Code extensions: Go (golang.go), ESLint, Prettier, Tailwind CSS IntelliSense | |
| **RedisInsight** or `redis-cli` | Inspect the permission cache and token denylist |
| **Bruno** or Postman | Endpoint testing (curl works too — smoke tests are in the READMEs) |

### Not needed
Android Studio / Xcode (only for native builds; Expo Go covers development) ·
Kubernetes / minikube · Terraform (Stage S only) · pnpm (npm workspaces in use)

### If you want to avoid Docker
Install Postgres 17 natively + Memurai (Redis-compatible for Windows) or run
Redis inside WSL2, then point `DATABASE_URL` / `REDIS_URL` at them and run
`make migrate-control && make migrate-tenants && make run`. **Docker Desktop is
still the recommended path** — the compose file is identical to what runs on the
Stage D VPS and Stage S EC2 box, so it is the environment you are actually
deploying.

### First run

**Windows / PowerShell** (the developer's environment — `cmd.exe` has no `cp`,
`make` or `openssl`, so the project does not depend on any of them):

```powershell
# ── backend ────────────────────────────────────────────────
cd school-erp-backend
.\make.ps1 setup          # creates .env + generates the RS256 keypair
.\make.ps1 up             # postgres + redis + migrate + api + worker
.\make.ps1 bootstrap      # prompts for the first platform admin

# ── frontend ───────────────────────────────────────────────
cd ..\school-erp-frontend
npm install
npm run setup             # creates apps/web/.env.local (cross-platform Node script)
npm run web               # http://localhost:3000
```

If PowerShell blocks the script: `Set-ExecutionPolicy -Scope CurrentUser RemoteSigned` (once).

**macOS / Linux / Git Bash:** `make setup && make up`, then
`go run ./cmd/bootstrap -email … -password …`.

**Neither available?** Every target is a plain Go command:
`go run ./cmd/keygen` · `go run ./cmd/migrate -target=all` ·
`go run ./cmd/bootstrap …` · `go run ./cmd/api`.

`cmd/keygen` exists specifically so key generation never depends on `openssl`
being on PATH.

### R0 smoke test (already run — kept as the reference flow)

This was the first execution of the SQL migrations and the provisioning flow, and
it found two defects. It is still the fastest way to confirm a virgin database is
healthy after a reset.

```bash
# 1. platform admin logs in → capture access_token
curl -s localhost:8080/api/v1/auth/login -H 'content-type: application/json' \
  -d '{"identifier":"you@example.com","password":"a-long-password"}'

# 2. provision a school — creates schema, runs migrations, seeds 8 roles,
#    creates primary branch + the school's first super_admin
curl -s localhost:8080/api/v1/schools \
  -H "authorization: Bearer $PLATFORM_TOKEN" -H 'content-type: application/json' \
  -d '{"name":"Delhi Public School Ranchi","slug":"dps-ranchi",
       "branch_name":"Main Campus","branch_code":"MAIN",
       "admin_name":"Principal","admin_email":"principal@dps.example",
       "admin_password":"another-long-password"}'

# 3. that school's admin logs in and sees only their own schema
curl -s localhost:8080/api/v1/branches -H "authorization: Bearer $SCHOOL_TOKEN"

# 4. web: sign in as the school admin → /branches → add a branch
```

Also verify in the DB: `\dn` should show `control` and `school_dps_ranchi`; the
school's `roles` table should contain 8 rows.

### Rebuilding the demo from an empty database

Run this after a Docker reset — it is the exact sequence used to restore the
demo after R2, and it verifies the whole R0→R2 path in about three minutes.

```bash
docker compose up -d --build                       # 5 control migrations run automatically
docker compose run --rm --entrypoint bootstrap api \
  -email admin@erp.local -password 'PlatformAdmin!2026' -name 'Platform Admin'

# provision a school as the platform admin (POST /api/v1/schools) — this creates
# the schema, runs all 8 tenant migrations and seeds the 8 system roles
# then:
docker compose run --rm --entrypoint seed api -school dps-ranchi
```

**Order matters.** `seed` links the teacher, student and parent logins to real
records, so it must run *after* at least one enrolled student with a guardian
exists. On an empty school it says so rather than pretending:
`no enrolled student with a guardian yet — student and parent logins stay unlinked`.
Re-run it after creating students; it is idempotent.

A super_admin is school-wide, so `POST /classes` and `POST /staff` require an
explicit `branch_id` — `branch_id is required for school-wide users` is the
correct response, not a bug.

### Absence-alert smoke test — the whole notification path in four commands

```bash
# 1. mark a student whose primary guardian has a login absent (web app or API)
# 2. resolve the absentees into outbox rows
docker compose run --rm --entrypoint enqueue api \
  -type attendance:absence.alerts -school dps-ranchi \
  -payload '{"branch_id":"<branch-uuid>","date":"<yyyy-mm-dd>"}'

# 3. drain the outbox (or wait up to 5 minutes for the notify:tick cron)
docker compose run --rm --entrypoint enqueue api -type notify:send -school dps-ranchi
```

```sql
-- the row must carry a user_id, and land 'sent' rather than 'skipped'
SELECT kind, status, channel, phone, user_id IS NOT NULL AS has_user, last_error
  FROM school_dps_ranchi.notifications WHERE kind = 'attendance.absent';
```

**To exercise the fallback chain**, run a worker with the paid channels turned
off. Note the value — an *empty* `NOTIFY_LOG_CHANNELS` falls back to the default
(every channel on), so use a string that names no real channel:

```bash
docker compose stop worker
docker compose run --rm -d -e NOTIFY_LOG_CHANNELS=none --name w_inapp --entrypoint worker api
# …mark absent on a different date (dedupe_key is per student per day), enqueue…
docker rm -f w_inapp && docker compose up -d worker
```

The row should then read `channel = in_app` with
`last_error = "whatsapp: channel not configured; sms: channel not configured; …"` —
the declines are recorded, not swallowed.

### Environment: the host disk

Docker Desktop's VM disk lives on `C:`. When `C:` fills, the VM filesystem goes
**read-only** and the failure looks like a database bug — Postgres reports
`could not open file "base/…": Read-only file system` and `docker build` fails
the same way. This cost an hour during R2. Free space first, then restart Docker;
`go clean -modcache`, `go clean -cache` and `npm cache clean --force` reclaim
~3.5 GB and all regenerate. Moving the disk image to another drive (Docker
Desktop → Settings → Resources → Advanced) is the permanent fix.

Under memory pressure `go build` can also die with
`runtime: failed to create new OS thread`. `go build -p 2` works around it.

### Not yet done — do these
- ~~GitHub Actions workflow~~ — **done in R3 stage 0**, see §11.3.
- `npm run lint` is broken: ESLint was never configured, so `next lint` opens an
  interactive prompt. Deliberately left out of CI; needs its own pass.
- `go test -race` runs in CI but has never been run locally on this machine —
  there is no gcc on it, and `-race` requires cgo.

---

## 13. Where to resume

**R4 is under way — stage 1 (the timetable) is done.** Next in R4: the bell
schedule and slot editors, then Homework, then substitution basics.

**R3 is complete.** Stages 0–6: CI, login provisioning, the double-entry ledger,
fees as configuration, invoicing/collection/receipts/passbook, online payment
with a verified idempotent webhook, and parent surfaces on web and mobile. The
handbooks now generate from Markdown with a CI check, so `HANDOFF.html` cannot go
stale again.

**R0–R3 is the sellable demo, and it is done.** The next release is R4.

Before starting it, two things found late in R3 are worth carrying forward:

1. **`httpx.DenyOwnScope` is now required of any cross-student listing.** Fees leaked a
   branch-wide dues register to parents because permission was checked and scope
   was not. Attendance had it right; fees did not. Assume the next module will
   get it wrong unless someone looks.
2. **Wiring a real gateway SDK** is the one part of online payment that is
   structurally complete but unexercised — it needs merchant credentials.

**Original R3 framing, for context:**

Modules: ledger core, Fee Collection, Online Fee Payment, Passbook, receipts.
Ledger first so Income/Expense/Payroll/Money Map (R6) are views over one table
rather than four new ones. **R0–R3 is the sellable demo.**

**Carried into R3 — highest first:**

1. ~~**Provision logins at admission and at staff creation.**~~ **Done — R3
   stages 1a–1c.** It had surfaced three separate times before it was picked up.
   `cmd/seed` is no longer the only thing that sets `user_id`. See §11.3.
2. ~~**Add a CI workflow.**~~ **Done — R3 stage 0.**
3. **Move import execution to the worker.** The blocker is gone: the worker is
   tenant-aware and the job/row tables already model the async states.
4. **Schedule absence alerts.** `attendance:absence.alerts` works but is only
   ever enqueued by hand. It needs a per-branch cron honouring
   `attendance_settings.notify_after`, which the schema already carries.
5. **Enable RLS.** Policies are defined but not active; branch scoping is
   repository-layer only. Now that ~10 repositories exist, there is finally
   enough surface to test `FORCE ROW LEVEL SECURITY` against.
6. **The scheduler assumes one worker replica.** At two, both enqueue the same
   cron job. Asynq's `PeriodicTaskManager` with a Redis lock is the fix, needed
   before the worker is first scaled out — not before.
7. Provisioning still does not create an academic session, so a new school's
   first screen is the setup state on `/classes`.
8. `notifications` is unpartitioned. At ~250 absence alerts/day plus circulars it
   is ~100k rows/school/year — fine now, revisit before it is not.

**When building R3, follow the established patterns exactly:**
- New tenant tables → a new `internal/platform/database/sql/tenant/000009_*.up.sql`
- New permissions → append to `control/00000N_seed_permissions.up.sql` **and** to
  the `PermissionCode` union in `packages/types/src/permissions.ts` in the same commit
- Backend module → `internal/modules/<name>/{model,repository,service,handler}.go`
- Repositories take `pgx.Tx`, never a pool
- Register routes into `tenantScoped` with `middleware.RequirePermission("...")`
- Frontend: types → `packages/types/src/<module>.ts`; API call →
  `packages/api-client/src/endpoints.ts` (screens never call `fetch` directly);
  screens → `apps/web/src/app/(app)/<module>/`; one `NAV` entry in `lib/nav.ts`
- Tables with `branch_id` get an RLS policy using `current_branch_scope()`
- Any table expected to exceed ~10M rows/year is partitioned by month **in its
  first migration**

**Open questions, still open:**
- ~~Multi-tenant login~~ — **decided and shipped, R3 stage 1a.** Identifiers are
  unique per `(tenant_id, …)`; `school_code` on login is optional and asked for
  only when the identifier is ambiguous. See §11.3 and the decision log.
- Admission number format — likely per-school configurable (`settings` table).
- Whether e-Records and Student Management share one `persons` table or stay
  separate for students vs staff.
- Addressing a staff *role* ("all accountants") in a notice needs `control.users`,
  which a Bridge/Silo tenant cannot join to. Either mirror role membership into
  the tenant schema or accept the limitation permanently.

**Working agreement:** phases are gated. Complete one, present it, wait for
approval before the next. Do not pre-generate later phases. Report honestly what
was verified versus what only compiles.

---

## 14. Decision log — reversals, so they are not re-argued

| Decision | Originally | Changed to | Why |
|---|---|---|---|
| Hosting | DigitalOcean Bangalore | **AWS ap-south-1** | DPDP/procurement optics + Activate credits outweigh ~2× price |
| Tenancy | Shared schema + `tenant_id` | **Schema per school** | Premise changed from "many small tenants" to "few 3k–10k-student tenants" — flips table size, blast radius, and per-school export |
| MVP sizing | "~few hundred students, $85/mo" | **25k students, ~$800/mo** | Original assumption was wrong; floor is 3k students *per school* |
| Infra staging | Straight to AWS | **Stage D → P → S** | Demo must exist before funding; portability rules make migration a weekend |
| Package manager | pnpm | **npm workspaces** | pnpm not installed locally; switching later is one file |
| Migration tool | golang-migrate | **hand-rolled (~120 lines)** | golang-migrate assumes one schema with one version pointer; we need N schemas each with their own, under an advisory lock |
| Mobile React version | hand-pinned | **`npx expo install` resolves** | Hand-pinning produced duplicate React copies and a build failure |
| Setup commands | `cp` / `make` / `openssl` | **`cmd/keygen`, `make.ps1`, `npm run setup`** | None of the three exist on Windows `cmd.exe`; the documented setup failed at line 1 |
| `CREATE EXTENSION` | unqualified | **`WITH SCHEMA public`** | Under `SET LOCAL search_path`, extensions install into the *first* schema on the path, making the types invisible everywhere else |
| audit_log partitions | function defined, never called | **created in 000001, before any rows exist** | Postgres validates a new partition's range against existing DEFAULT-partition rows and refuses (SQLSTATE 23514) once data has accumulated |
| Trusted proxies | hardcoded RFC1918 | **`TRUSTED_PROXIES`, default empty** | The Docker bridge sits inside `172.16.0.0/12`, so any client on it could forge `X-Forwarded-For` — bypassing the per-IP login throttle and poisoning the audit log |
| Postgres host port | 5432 | **55432** | The PostgreSQL Windows installer that ships with pgAdmin 4 auto-starts a service on 5432; host connections reached it instead of the container and failed as "password authentication failed for user erp" |
| Admission `branch_id` | required in the request | **derived from `class_id`** | A class belongs to exactly one branch, so accepting both only created a way for them to disagree |
| Import execution | presigned S3 upload + async worker | **in-request, capped at 5000 rows, error report generated on demand** | No R2 credentials locally and the worker is not tenant-aware. Generating the report from staging is also strictly better: no stale artifacts. Schema and API already support the async form |
| Worker | Redis-only, no DB | **tenant-aware runtime** (`platform/worker`) | Every job that matters runs inside one school's schema; handlers receive a pinned `pgx.Tx` and never see a pool, so a job cannot query the wrong one |
| `staff_attendance` | partitioned like students | **plain table** | ~60k rows/year against ~9M — partitioning is maintenance for no gain |
| Teacher attendance scope | `branch` | **`own`, resolved via `staff.user_id`** | Branch scope lets any teacher rewrite any section's register, the most abusable write in the product |
| Attendance denominator | days that were marked | **calendar working days** | Dividing by marked days silently excludes every day nobody took the register, which flatters the school and misleads the parent |
| Notification delivery | call the provider, log the result | **outbox row first, then provider** | A crashed worker retries from the table, an outage is a status, and "did the parent get it" is a `SELECT` rather than a vendor support ticket |
| Unconfigured channels | omitted from the registry | **registered, decline explicitly** | A missing provider reports "no provider", which reads like a deployment bug; "channel not configured" reads like a plan the school has not bought |
| Log provider addressing | phone → email → tokens for every channel | **per-channel address** | It "delivered" a push to a phone number: the fallback chain stopped there and a parent with no app installed got nothing, while the outbox recorded a success |
| Prettier | no config, hand-formatted | **`.prettierrc.json` matching the existing style** | Running the tool with defaults rewrote every file to double quotes; the config makes the existing style enforceable instead of conventional |
| Login identifiers | globally unique email/phone | **unique per `(tenant_id, …)`, `NULLS NOT DISTINCT`** | A parent with a child at each of two schools was unrepresentable. Auto-provisioning at admission is what makes it bite, and the swap is one index now versus a live migration across every school schema later |
| Multi-tenant login | *(open question since R0)* | **per-tenant identifiers + optional `school_code`; rejected the global-identity + `user_tenants` join** | The join turns `users.tenant_id` from a column into a lookup, and that column is what the JWT, the refresh-token family and the Redis RBAC cache key are all built on. One user row still belongs to exactly one school |
| Asking for the school at login | *(assumed mandatory)* | **only when the identifier is ambiguous** | Demanding it from everyone to serve the rare case is a worse product for the common one, and it would have broken every existing login |
| Login provisioning | intended to be atomic with admission | **retryable worker job** | A Bridge/Silo tenant's pool is a different *database*, so a tenant transaction cannot reach `control.users` at all; even at Pool tier it is a different connection. Atomicity was never available |
| `turbo` version | floating `^2.3.3` | **`packageManager` pinned** | 2.10.7 made the field mandatory, which silently killed every root npm script — including the ones CI was about to depend on |
| Guardian logins | one per guardian on file | **primary guardian only** | Three adults per student triples the account count to serve one family; the second parent is added deliberately when asked for |
| Student logins | an age or class rule | **queued for all, skipped when there is no phone or email** | A young child has no contact details on record, so the data already encodes the policy — and it stays correct without tracking each school's rule |
| `invited` accounts | could not sign in | **`canSignIn` admits them; changing the password promotes to `active`** | The provisioned account was unusable and reported itself as *suspended*. Caught end to end, not by the type checker or the unit tests |
| Credential delivery | a set-password token flow | **one-time password over the existing outbox** | A token table, an endpoint and a screen for a flow whose whole job is what `must_change_password` already does. Revisit if SMS delivery proves unreliable |
| Branch on a school-wide write | `branch_id` required | **`httpx.ResolveWriteBranch`; a single-branch school is not asked** | `super_admin` holds `school` scope, so `BranchFilter` returns nil — the school's own owner could not create a class, publish a notice, add staff or declare a holiday from the web app at all |
| File downloads | `<a href>` to the API URL | **authenticated fetch → blob → `saveFile`** | The access token is in memory by design, so a link navigation arrives with no `Authorization` header and the API correctly answers 401 |
| Per-school variation | whatever each module chose | **standing rule: configuration is data, per branch with a school-wide fallback** (§11.4) | A change that needs a migration or a deploy is a change the school cannot make for itself — the failure mode that matters most when selling to many schools |
| `settings` scope | `PRIMARY KEY (key)` with a `branch_id` column | **`UNIQUE NULLS NOT DISTINCT (key, branch_id)`** | Two branches could never hold the same setting; the second INSERT collided and a chain's campuses were silently forced onto one value |
| Payment methods | a CHECK list | **`payment_modes` table, each mapped to a ledger account, optionally per branch** | Schools add and drop methods every year, and a migration is not something a school can do for itself |
| Receipt numbering | a fixed pattern | **format string per branch** (`{PREFIX}/{SESSION}/{SEQ}`) | Campuses are audited separately and number their receipts separately |
| Fee concessions | a smaller amount on the assignment | **their own rows, posted to an expense account** | "What did we give away, and to whom" is asked every year and a netted-down figure cannot answer it |
| Flat concessions | applied per matching line | **applied once to the matched total, spread by largest remainder** | ₹1,000 off applied to three terms gives away ₹3,000; truncated proportions lose paise on every bill |
| Published fee structures | editable | **frozen; changing a published fee means a new structure** | Editing amounts already billed against silently disagrees with invoices the parent already holds |
