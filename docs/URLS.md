# Addresses and ports

Who calls whom: the client talks to Laravel with an API key. The dashboard browser talks only to Next.js, and Next.js forwards requests to Laravel. Workers and Laravel call the Go service; it does not need to be reachable from outside, and port 18090 should be closed on a server: the service has no authentication and returns the proxy password. The worker does not listen on HTTP and talks through Redis.

## Ports

| Service | Host port | `.env` variable |
|---|---|---|
| Dashboard (Next.js) | 3000 | `WEB_HOST_PORT` |
| Laravel API | 8000 | `API_HOST_PORT` |
| Go proxy-service | 18090 (8090 inside the network) | `PROXY_HOST_PORT` |
| Postgres | 127.0.0.1:5432 | — |
| Redis | not published (6379 inside the network) | — |
| Xdebug, dev only | 9003, the connection goes from the container to the host | — |

## Public API

Laravel, `http://localhost:8000`. The key is sent in `X-API-Key` or `Authorization: Bearer`. The limit is 60 requests per minute per key. Routes: `api/routes/api.php`.

| Method | Path | What it does |
|---|---|---|
| GET | `/api/search?q=&country=&hl=&page=&timeout=&no_cache=` | Search. Waits for the result and returns 200. Defaults: `country=us`, `hl=en`, `page=1`, `timeout=30`. Errors: 401, 403, 422, 429, 502, 503 with `Retry-After`, 504 |
| GET | `/api/searches/{id}` | A past search of the user who owns the key. 200 with the SERP, 202 while the request is in progress, 404 or the original error |
| GET | `/up` | Whether Laravel is alive. Used by the compose healthcheck |

## Dashboard: Next.js

`http://localhost:3000`. The browser calls these addresses. Code: `dashboard/app/api/`.

| Method | Path | What it does |
|---|---|---|
| POST | `/api/session` | Sign in. Calls Laravel `/api/auth/login` and stores the token in an httpOnly cookie for 7 days |
| DELETE | `/api/session` | Sign out. Calls `/api/dashboard/logout` and deletes the cookie |
| any | `/api/backend/<path>` | Forwards the request to Laravel `/api/dashboard/<path>` with the token from the cookie. Returns 401 without a cookie |

Pages: `/login`, `/` (Overview), `/requests/{id}`, `/proxy`, `/playground`, `/keys`.

## Dashboard: Laravel

Only the Next.js server calls these addresses, with a Sanctum token. Everything except login lives under `/api/dashboard`.

| Method | Path | What it does |
|---|---|---|
| POST | `/api/auth/login` | Sign in with email and password and return a token. Limit of 10 per minute |
| POST | `/logout` | Revokes the token |
| GET | `/me` | Current user |
| GET, POST | `/keys` | List keys and create one. A new key is shown once |
| DELETE | `/keys/{id}` | Revoke a key |
| GET | `/requests?limit=50&status=` | Request feed, at most 200 |
| GET | `/requests/{id}` | A request with its attempts and result |
| GET | `/requests/{id}/raw` | Raw HTML. Present only after a parser error, stored for 24 hours |
| GET | `/stats?window=15` | Success rate, p50 and p95, attempts, cache, and queue depth over a window in minutes |
| GET | `/workers` | Workers by heartbeat, and queue depth |
| GET | `/proxy/sessions` | Session list. Forwarded to Go `/v1/sessions` |
| GET | `/proxy/health` | Gateway health. Go `/v1/endpoint/health` |
| GET | `/proxy/stats` | Pool aggregates. Go `/v1/stats` |
| POST | `/playground` | Search from the UI. Same path as `/api/search`, without an API key |

## Go proxy-service

Inside the network `http://proxy:8090`, from the host `http://localhost:18090`. No authentication. Routes: `proxy/internal/router.go`. Fields and logic are described in [FLOW.md](FLOW.md).

| Method | Path | Caller | What it does |
|---|---|---|---|
| POST | `/v1/leases` | worker, before every attempt | Issues a session and `proxy_url`. 400 on a bad request, 503 with `Retry-After` when the gateway is down or the pool is exhausted |
| POST | `/v1/leases/{id}/report` | worker, after an attempt | Accepts the outcome, releases the lease, and decides whether to penalize the session. A repeated report is safe |
| GET | `/v1/sessions?state=&country=&limit=` | Laravel | Session list without passwords |
| GET | `/v1/stats` | Laravel | Pool by state and country, outcomes over 5 minutes, traffic spent on gateway probes |
| GET | `/v1/endpoint/health` | Laravel | Gateway status, success rate, latency, and the last 50 measurements |
| GET | `/healthz` | compose healthcheck | Whether the process is alive |
| GET | `/metrics` | Prometheus | `proxy_*` metrics |

## Redis keys

The table of keys Laravel and the worker use to talk to each other is in [README.md](README.md#redis-keys).
