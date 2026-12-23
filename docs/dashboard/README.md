# Dashboard (Next.js)

**Responsible for:** sign-in, watching the system in real time, managing keys, and running a manual request.

## Stack
Next.js 16 (App Router), React 19, TypeScript, no UI libraries.

## Flows
- **Login:** form → `POST /api/session` (Next) → Laravel `/api/auth/login` → Sanctum token in an httpOnly cookie. The browser never sees the token.
- **Data:** `/api/backend/*` (Next, BFF) → Laravel `/api/dashboard/*` with `Bearer`. Live data is polled every 2–5 s, the key list every 10 s.

## Screens
| Screen | What it shows |
|---|---|
| Overview | number of requests, success rate, p50/p95, attempts, cache hits, queue, workers, per-minute chart, request feed (20 per page, cursor pagination) |
| Request | parameters, attempt timeline (session, IP, mode, outcome), organic results, ads, PAA, related searches, JSON |
| Proxy & sessions | gateway health with probe history, pool by state, outcomes over 5 minutes, traffic spent on checks, session table with remaining life and a cooldown countdown (50 per page, cursor pagination) |
| Playground | a request from the UI, the result, and the response JSON |
| API keys | create (the key is shown once), revoke |

## Settings
`LARAVEL_URL` is the Laravel address used by the Next.js server.

### Pagination

Both lists page with cursors, newest first. The server returns an opaque `next_cursor` for the next, older page, and the dashboard keeps the cursors of the pages already shown, for "← Newer". A cursor marks the last row (`created_at`, then `id`), so rows that arrive while you page go to the front and do not shift or repeat what you see, as offsets would. Page 1 has no cursor, so it stays live while polling. The Laravel list uses `cursorPaginate()` on the `(user_id, created_at)` index; the Go list applies the same order to its in-memory sessions.

