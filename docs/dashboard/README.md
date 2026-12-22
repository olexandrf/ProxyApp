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
| Overview | number of requests, success rate, p50/p95, attempts, cache hits, queue, workers, per-minute chart, request feed |
| Request | parameters, attempt timeline (session, IP, mode, outcome), organic results, ads, PAA, related searches, JSON |
| Proxy & sessions | gateway health with probe history, pool by state, outcomes over 5 minutes, traffic spent on checks, session table with remaining life and a cooldown countdown |
| Playground | a request from the UI (with optional [test mode](../api/README.md#test-mode)), the result, and the response JSON |
| API keys | create (the key is shown once), revoke |

## Settings
`LARAVEL_URL` is the Laravel address used by the Next.js server.
