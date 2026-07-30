# school-erp-frontend

Turborepo monorepo. Two deployables, shared contract.

```
apps/web      Next.js 15 (App Router) — admin, accountant, teacher, librarian
apps/mobile   Expo (SDK 57) — ONE role-aware app for parent/student/teacher/admin
packages/types       wire types + permission helpers, mirrors the Go DTOs
packages/api-client  transport, auth, refresh, error shaping — used by both apps
```

## Run

```bash
npm install
npm run setup      # creates apps/web/.env.local — works on Windows, macOS, Linux

npm run web        # http://localhost:3000
npm run mobile     # Expo dev server
npm run typecheck  # all workspaces
```

`npm run setup` is a Node script rather than `cp` in package.json, because
`cmd.exe` has no `cp` and PowerShell wants `Copy-Item` — a shell command would
only work on some machines.

The Go API must be running on `:8080` (see `school-erp-backend`).

Package manager is **npm workspaces**, not pnpm — pnpm was not installed in this
environment. Switching later is a `pnpm-workspace.yaml` and one CI line.

## Auth, and why it differs per platform

|            | Access token      | Refresh token                     | Refresh path        |
| ---------- | ----------------- | --------------------------------- | ------------------- |
| **web**    | React memory      | httpOnly `erp_rt` cookie          | Next BFF route → Go |
| **mobile** | memory + keychain | OS keychain (`expo-secure-store`) | direct to Go        |

Web never lets JavaScript read the refresh token, so an XSS bug cannot steal a
30-day session. Mobile has no httpOnly equivalent, so the keychain is the
boundary. `ApiClient` accepts a `refreshHandler` override, which is the single
seam that lets one client serve both models.

**Single-flight refresh** ([client.ts](packages/api-client/src/client.ts)) is not
optional given rotating refresh tokens: a dashboard firing six queries on mount
with an expired token would otherwise send six refreshes, five of them presenting
a token the first already rotated — the backend reads that as a replay and its
reuse detection logs the user out. The in-flight promise collapses them to one.

## Permission-driven UI

Navigation and action buttons are gated on the **permission set** returned by
`/auth/me`, never on `role === 'x'`. Roles are editable per school (the Roles &
Permissions screen), so a role check goes stale the first time a school clones and
tweaks one. See [nav.ts](apps/web/src/lib/nav.ts) and `can()` in
[permissions.ts](packages/types/src/permissions.ts).

UI gating is convenience. The API gate is the security boundary — every route is
re-checked by `RequirePermission` server-side.

## Adding a module (R1 onward)

1. `packages/types/src/<module>.ts` — DTOs; append codes to `PermissionCode`
2. `packages/api-client/src/endpoints.ts` — one namespace
3. `apps/web/src/app/(app)/<module>/` — screens
4. `apps/web/src/lib/nav.ts` — one `NAV` entry with its permission
5. mobile tabs only if the module has a parent/student/teacher surface

Screens never call `fetch` directly. If a screen needs a new call, it goes in
`endpoints.ts` first.

## Status

R0 complete: monorepo, shared types + API client, web auth flow (login → BFF
cookie → session rehydrate on reload → logout), permission-driven app shell,
branches screen as the representative tenant-scoped CRUD, Expo app shell with
keychain-backed session and role-aware tabs.

Verified: `tsc --noEmit` clean in all four workspaces; `next build` succeeds
(10 routes). **Not verified end-to-end against the running Go API** — that needs
Postgres, which had no Docker in this environment. Start the backend, run the
README smoke test there, then sign in here.
