# Scaling

The goal is more successfully parsed SERPs per second at the same success rate and the same cost per request. Bottlenecks are listed in the order they will start to constrain throughput, and each measure says whether it is in the code.

## What hits first

| # | Bottleneck | Why | What to do about it |
|---|---|---|---|
| 1 | Proxy traffic and blocks | We pay per gigabyte, and as the request rate grows Google returns `/sorry` more often | Hit Google less often and treat IPs more carefully |
| 2 | The browser in the worker | Starting a browser costs hundreds of megabytes of memory and seconds of CPU | Start it as rarely as possible, and separately from the lightweight workers |
| 3 | Waiting in the API | While a request waits for its result, a PHP process is busy | Do not hold a process for the duration of the wait |
| 4 | Go proxy-service | Pool state is in memory, so there is a single replica | Move the state out of the process |
| 5 | Postgres | Every request writes the request, the attempts, and the SERP JSON | Partitions, and a separate store for logs |

## What is done and what is not

### 1. Traffic and blocks

| Measure | Status |
|---|---|
| Hybrid: the browser only warms up the session; later requests go over HTTP with its cookies | done |
| Successful SERPs cached in Redis for 10 minutes | done |
| Pace per IP: a session is issued no more than once every 10 seconds and no more than 30 times | done |
| Burned-IP list and session cooldowns | done |
| Gateway health from worker reports, with no probe traffic | done |
| Single-flight: identical concurrent requests make one trip to Google | not done |
| A second provider behind the same lease interface, chosen by success rate in that country | not done. The username template is already configurable, but there is one provider |

### 2. Browser

| Measure | Status |
|---|---|
| The browser starts only after a JS interstitial, and cookies are stored per session | done |
| The share of requests without a browser is visible on the dashboard | done |
| A separate warmer pool, so HTTP workers stay light | not done. The browser starts in the same worker |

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
| A Redis queue with backpressure; workers are added with `--scale worker=N` | done |
| `WORKER_CONCURRENCY` tasks per process | done |
| The worker drops expired jobs | done |
| If every attempt failed on the proxy side, the client gets 503 `proxy_unavailable` with `Retry-After`, not 502 | done |
| Redis Streams with a consumer group: acknowledgement, redelivery, priority queues | not done. A job taken by a crashed worker is lost, and the client gets 504 |

The worker limit is the number of free sessions. The pool ceiling `POOL_MAX_PER_COUNTRY` should be about 1.5 × workers × `WORKER_CONCURRENCY`.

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

- Success rate by country, and attempts per request. Rising blocks mean the proxy is the limit.
- p50 and p95 latency, and queue depth. A growing queue means not enough workers or sessions.
- `pool_exhausted` in `/v1/stats`. Non-zero means the pool is too small.
- `leases_expired`. Rising means workers are crashing or hanging.
- Share of requests without a browser. Falling means cookies live shorter than expected.
- Share of `parse_failed`. A spike means Google changed the layout.
- Proxy traffic per successful request. That is the direct cost of a request.
