# Architecture

```
Client ──API key──▶ Laravel (api) ──RPUSH serp:jobs──▶ Redis ◀──BLPOP── Python worker ×N
                       ▲   │                               │                 │  lease/report
                       │   └──BLPOP serp:result:{id}◀──────┘                 ▼
Next.js (dashboard) ───┘ (Bearer, BFF)              Go proxy-service ─ health ─▶ ProxyScrape gateway
                                         worker ──Chromium via proxy_url──▶ Google
Postgres: Laravel only. Go state is in memory.
```

| Part | Folder | Description |
|---|---|---|
| API and dashboard backend | `api/` | [docs/api](api/README.md) |
| Scraping workers | `worker/` | [docs/worker](worker/README.md) |
| Proxy service | `proxy/` | [docs/proxy](proxy/README.md), details in [FLOW.md](../proxy/docs/FLOW.md) |
| Dashboard | `dashboard/` | [docs/dashboard](dashboard/README.md) |

Three more documents: [urls.md](URLS) covers which addresses and ports do what, [scaling.md](SCALING) covers bottlenecks and what to do about them, and [DECISIONS.md](../proxy/docs/DECISIONS.md) covers why the system is built this way.

## Path of one request

1. The client calls `GET /api/search`. Laravel checks the key, the rate limit, and the parameters, then looks in the cache.
2. On a cache miss, Laravel writes the request to Postgres, enqueues a job in `serp:jobs`, and waits for the result in `serp:result:{id}` until the deadline.
3. A worker takes the job and makes up to three attempts. For each one it leases a new proxy session from Go, fetches Google through it, classifies the outcome, and reports that outcome to Go.
4. From the outcome, Go decides what to do with the session: return it to the pool, put it on cooldown, or retire it.
5. The worker puts the result, including every attempt, into Redis. Laravel stores it, caches a successful SERP, and responds to the client.

## Redis keys

| Key | Type | Writer | Reader | TTL |
|---|---|---|---|---|
| `serp:jobs` | list | api (`RPUSH`) | worker (`BLPOP`) | — |
| `serp:result:{id}` | list | worker (`LPUSH`) | api (`BLPOP`) | 120 s |
| `serp:raw:{id}` | string, HTML | worker, only on a parser error | api | 24 h |
| `serp:cache:{sha1}` | string, JSON | api | api | 10 min |
| `serp:workers:{worker_id}` | hash | worker, every 5 s | api | 15 s |
| `jar:{session_id}` | string, JSON cookies | worker | worker | 1 h |

## Scaling

The API is stateless, workers are added with `docker compose up --scale worker=N`, and proxy sessions are free and created on demand. Proxy traffic and blocks will constrain throughput first, then the browser in the worker and the 16 PHP processes occupied by waiting. Bottlenecks in order, and what is and is not done, are in [scaling.md](SCALING).

## Maintainability

- Services talk through two contracts: JSON in Redis and the Go HTTP API. Both are described in the per-component docs.
- The worker reports only facts; penalty rules live in Go. Changing them means changing one place.
- Tests: Go (`go test -race`, fake clocks), the worker (pytest against saved HTML pages), Laravel (feature tests with a stand-in worker).

## Resilience

- The worker makes up to three attempts within the deadline, each with a new session. A blocked session goes on cooldown, and its IP is added to the burned list.
- When the provider gateway is down, Go answers a lease with 503 immediately and lets one probe request through every 10 seconds. Workers do not spend attempts for nothing.
- Errors are predictable: 502 `upstream_blocked` or `parse_error`, 503 `proxy_unavailable`, 504 `timeout`. One format: `{"error": {"code", "message", "request_id"}}`.
- Successful SERPs are cached for 10 minutes, so repeat requests do not hit Google.
- A lease has a TTL, so a crashed worker does not hold a session. The worker drops expired jobs.
