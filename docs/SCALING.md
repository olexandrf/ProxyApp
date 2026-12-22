# Scaling

The goal is more successfully parsed SERPs per second at the same success rate and the same cost per request. Bottlenecks are listed in the order they will start to constrain throughput, and each measure says whether it is in the code.

## What hits first

| # | Bottleneck | Why | What to do about it |
|---|---|---|---|
| 1 | Proxy traffic and blocks | We pay per gigabyte, and as the request rate grows Google returns `/sorry` more often | Hit Google less often and treat IPs more carefully |
| 2 | The browser in the worker | Every request renders a page in Chromium, which costs far more memory and CPU than a plain HTTP request | Render as rarely as possible, and separately from lightweight HTTP workers |
| 3 | Waiting in the API | While a request waits for its result, a PHP process is busy | Do not hold a process for the duration of the wait |
| 4 | Go proxy-service | Pool state is in memory, so there is a single replica | Move the state out of the process |
| 5 | Postgres | Every request writes the request, the attempts, and the SERP JSON | Partitions, and a separate store for logs |

## What is done and what is not

### 1. Traffic and blocks

| Measure | Status |
|---|---|
| Images, fonts, and media are not loaded in the browser | done |
| Hybrid: the browser only warms up the session; later requests go over HTTP with its cookies | not done. Every request that misses the cache opens a page in Chromium |
| Successful SERPs cached in Redis for 10 minutes | done |
| Pace per IP: a session is issued no more than once every 10 seconds and no more than 30 times | done |
| Burned-IP list and session cooldowns | done |
| Gateway health mostly from worker reports; the paid check is one small plain-HTTP request a minute, plus one after a gateway failure | done |
| Single-flight: identical concurrent requests make one trip to Google | not done |
| A second provider behind the same lease interface, chosen by success rate in that country | not done. The username template is already configurable, but there is one provider |

### 2. Browser

| Measure | Status |
|---|---|
| One Chromium process per worker, started once; each attempt gets its own context | done |
| Cookies are stored per session and reused by the next request on it | done |
| Plain HTTP first, with the browser only after a JS interstitial | not done |
| A separate browser pool, so HTTP workers stay light | not done. It makes sense only after the HTTP mode exists |

### 3. API

| Measure | Status |
|---|---|
| Stateless API: the result is waited on in Redis, and per-key limits live there too | done. Replicas can sit behind a load balancer |
| Octane or FrankenPHP instead of `artisan serve` | not done. Currently `PHP_CLI_SERVER_WORKERS=16`, so 16 concurrent requests per replica |
| Async mode: `202` immediately, then the result via `GET /api/searches/{id}` | not done. The endpoint exists and returns 202 while the request is in progress, but search itself is always synchronous |
| `503 queue_full` when the queue is longer than a threshold | not done. The error code exists in `ApiError`, but nothing checks the queue length, and overload shows up as timeouts |

### 4. Queue and workers

| Measure | Status |
|---|---|
| A Redis queue that absorbs bursts (its length is not limited, see `queue_full` above); workers are added with `--scale worker=N` | done |
| `WORKER_CONCURRENCY` tasks per process | done |
| The worker drops expired jobs | done |
| If every attempt failed on the proxy side, the client gets 503 `proxy_unavailable` with `Retry-After`, not 502 | done |
| Redis Streams with a consumer group: acknowledgement, redelivery, priority queues | not done. A job taken by a crashed worker is lost, and the client gets 504 |

The worker limit is the number of free sessions. The pool ceiling `POOL_MAX_PER_COUNTRY` should be about 1.5 × workers × `WORKER_CONCURRENCY`: the default of 50 covers about 8 workers with 4 tasks each if all traffic goes to one country. Blocks need more: a search that fails on captchas can put 20 sessions (`MAX_ATTEMPTS`) on a 15-minute cooldown, and cooling sessions count toward the ceiling. `docker-compose.yml` therefore sets it to 400, about 20 such searches per country in 15 minutes. Beyond that, searches wait for a session and may end in 503 `proxy_unavailable`.

### 5. Go proxy-service

| Measure | Status |
|---|---|
| A lease with a TTL: a crashed worker does not hold a session | done |
| Circuit breaker when the gateway is down | done |
| Pool and IP list in Redis with an atomic lease, so several replicas can run | not done. The HTTP API contract stays the same |

Before Redis there is an intermediate step: one Go replica per country, because country pools do not depend on each other.

### 6. Data

| Measure | Status |
|---|---|
| Indexes by user and time | done |
| Date partitions and a retention period for raw data | not done |
| Attempt logs in ClickHouse | not done |
| Queue and cache on separate Redis instances | not done. One Redis currently holds everything |

## The parser at scale

The parser is the main risk: one Google layout change breaks every request at once, and retries do not help.

| Measure | Status |
|---|---|
| A parser error does not penalize the session, otherwise the pool would die out | done |
| Raw HTML of failed parses is kept for 24 hours | done |
| `parser_version` is written into the result | done |
| Tests against saved pages | done |
| HTML of every request in object storage, so a new parser can be replayed over old pages without spending traffic | not done |
| An alert when the `parse_failed` share is above a threshold | not done |
| A set of pages by country, language, and block type in CI | not done |

Parsing itself is cheap: selectolax spends milliseconds per page, so it does not need to be scaled on its own.

## Metrics that show you have hit a limit

- Success rate, and attempts per request. The dashboard shows both overall; a breakdown by country has to be queried from Postgres. Rising blocks mean the proxy is the limit.
- p50 and p95 latency, and queue depth. A growing queue means not enough workers or sessions.
- `window_5m.pool_exhausted` in `/v1/stats`. Non-zero means the pool is too small.
- `window_5m.leases_expired` in `/v1/stats`. Rising means workers are crashing or hanging.
- Share of `parse_failed`. A spike means Google changed the layout.
- Proxy traffic per successful request, which is the direct cost of a request. Take it from the provider's account: the `bytes` we record is only the size of the final HTML, without scripts, styles, and protocol overhead.
