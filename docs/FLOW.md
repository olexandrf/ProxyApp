# Go Proxy Service: Sessions, Leases, Reports, and Checks

This document describes the implemented behavior of the Go service: it issues residential
proxy sessions, applies cooldowns and retirement rules, and observes the shared gateway.
[SESSION_STATES.md](SESSION_STATES.md) describes the session states.

## Request Flow

The Laravel API queues a search job in Redis. A worker takes it, requests a lease from the
Go service, fetches Google through the returned `proxy_url`, reports the outcome, and puts
the parsed result back in Redis. Laravel persists the request and attempts, then responds
to the client.

1. Go is not in the traffic path. It returns `proxy_url` and receives reports. If it
   fails, requests already in progress continue. Workers cannot get new leases, so they
   retry every 2 seconds while the job has time, then return `proxy_unavailable`.
2. Each retry uses a new lease and a different session. Workers pass failed sessions in
   `exclude_sessions`.
3. Workers report every attempt, including success. A missing report is released by lease
   expiry.
4. Workers report facts; Go applies the centralized penalty policy.

## HTTP API

The service has no authentication and is meant for the Docker network only.
`docker-compose.yml` also publishes it on 127.0.0.1:18090, for checks from the same machine.
Do not publish it on other interfaces, because a lease contains the proxy password. Responses are
JSON and timestamps use RFC 3339 UTC. Errors use `{"error":"<code>","message":"<text>"}`.
Only `POST /v1/leases` returns the proxy password.

### `POST /v1/leases`

Request:

```json
{"country":"us","ttl_sec":60,"worker_id":"w-3","job_id":"req_42","attempt":2,
 "exclude_sessions":["s_k3j9x2"]}
```

`country`, `worker_id`, and `job_id` are required. `ttl_sec` is optional, defaults to 60,
and must be 10–300 seconds. `attempt` is for statistics; `exclude_sessions` prevents a
session that already failed for this job from being returned again.

The response includes `lease_id`, `session_id`, `proxy_url`, last known `exit_ip`, country,
`fresh`, lease expiry, and session expiry. Go chooses the least-recently-used eligible idle
session. It rejects sessions used in the last 10 seconds, with a penalized IP, or with less
remaining life than the requested lease. If none is available, it creates a new session
until `POOL_MAX_PER_COUNTRY` is reached.

Errors: 400 `invalid_country` or `invalid_request`; 503 `endpoint_down` or
`pool_exhausted`. Every 503 includes `Retry-After` and `retry_after_ms`.

### `POST /v1/leases/{lease_id}/report`

```json
{"outcome":"captcha","latency_ms":2100,"http_status":302,"detail":"/sorry/index",
 "mode":"browser","bytes":48213,"observed_ip":"203.0.113.7"}
```

`outcome` is required, and `latency_ms` should always be sent. Optional fields record HTTP
status, short detail, mode, bytes, and a worker-observed IP. `keep_lease` is only for a client that must retry
the same session after `js_challenge`; the current worker does not use it. The worker also
never sends `geo_mismatch`: Go accepts it, but nothing produces it yet. It sends `unused` when
a page load timed out only because the client's own deadline made it shorter than
`ATTEMPT_TIMEOUT`: that says nothing about the session or the gateway.

Errors: 400 `invalid_outcome` or `invalid_request`; 404 `lease_not_found`.

| Outcome | Session action |
|---|---|
| `ok`, `empty` | Release and reset strikes. |
| `captcha` | Penalize IP; cooldown or retire the session. |
| `js_challenge` | Keep the lease only when `keep_lease` is true; otherwise release it. |
| `consent`, `google_5xx`, `parse_failed`, `unused`, `proxy_auth` | Release without penalty. |
| `proxy_error`, `timeout` | Short cooldown unless the gateway is already down. |
| `geo_mismatch` | Retire immediately. |

Reports are idempotent until ten minutes after the lease's expiry time. A repeated report
returns the saved response with `duplicate: true`. A late report returns `lease: "expired"`; it never
releases a newer lease. If another worker already holds the session, only a captcha is
remembered; otherwise the usual penalty applies.

### Read Endpoints

- `GET /v1/sessions?state=&country=&limit=&cursor=` (200 by default, 1000 at most) returns session state, reason, IP, lifetime,
  counters, lease holder, p50 latency, and bytes, newest first. `proxy_url` is never listed. The response is
  `{"items", "total", "next_cursor"}`: pass `next_cursor` back as `cursor` for the next page; it is `null` on the
  last page, and a malformed cursor gets 400 `invalid_cursor`. `total` counts every match, on all pages.
- `GET /v1/stats` returns state and country counts, a rolling five-minute window, IP
  penalties, probe costs, and lifetime totals.
- `GET /v1/endpoint/health` returns gateway status, success rate, latency, consecutive
  failures, and the latest 50 measurements.
- `GET /healthz` returns 200 when the process is alive.
- `GET /metrics` exposes Prometheus metrics for sessions, leases, reports, probes,
  endpoint availability, and penalized IPs.

## Session Lifetime and Cooldown

The provider does not report a session's remaining lifetime, so Go estimates it as:

```text
session_expires_at = min(born_at + SESSION_LIFETIME_MIN - SAFETY_MARGIN,
                         born_at + SESSION_MAX_AGE)
```

The default useful lifetime is 40 minutes. A session with insufficient time for a lease is
not issued. Penalized sessions cool down only if sufficient lifetime remains for both the
cooldown and `MIN_USEFUL_LIFE`; otherwise they retire.

| Condition | Result |
|---|---|
| `geo_mismatch` | Retire. |
| Second captcha with no success in between | Retire as `captcha_repeat`. |
| `proxy_error` or `timeout` that brings strikes above `MAX_STRIKES` | Retire as `strikes`. |
| Enough remaining lifetime | Enter `cooling`. |
| Otherwise | Retire as `short_life`. |

`proxy_error` and `timeout` cooldowns double with each strike, and every cooldown varies by
±20% so that sessions do not return together. Strikes reset after a success or when the
session's exit IP changes.

Captcha also penalizes the observed exit IP for `IP_PENALTY_CAPTCHA`. The same provider IP
may appear under another session, so it is avoided separately from session cooldown. Go learns an exit IP only from Google's block
page, so the IP of a session that was never blocked is unknown.

## Gateway Health

Health combines worker reports with active probes through a rotating, non-session proxy:

- Probe at startup and every minute.
- Probe after `proxy_error`, `proxy_auth`, or `timeout`: at once, or as soon as ten seconds
  have passed since the prior probe.
- Re-probe every 30 seconds while the endpoint is down.

`healthy` requires at least 90% success; `degraded` is 50–90% success or p95 over five
seconds; `down` is below 50% or three consecutive failures, and
only when Go's own probe has failed too. Worker reports alone lead to `degraded` at most, so a
few slow pages cannot stop every search. Rates use the last 20 measurements and
need at least five. A 407 from the gateway (wrong credentials or no traffic left) counts as
a failure with reason `auth_failed`. Three
successes are required to leave `down`. While down, the circuit breaker returns 503 but
permits one trial lease every ten seconds.

## Session Lifecycle

```text
idle -- lease --> leased -- normal report or expiry --> idle
                    |
                    +-- penalized report --> cooling --> idle
                    +-- repeated captcha, strikes, geo mismatch, or short life --> retired

idle -- max age or max uses --> retired
```

The maintenance loop runs every two seconds, expires leases, completes cooldowns, retires
aged or exhausted sessions, and prunes old IP and lease records. Retired sessions remain
visible for 30 minutes. The default pool limit is 50 sessions per country; size it at about
1.5 × workers × `WORKER_CONCURRENCY`.

## Configuration

In Docker, the service receives only the variables listed under `x-proxy-env` in
`docker-compose.yml`; add others there. In the dev setup `proxy/.env` is read as well.
Durations use Go syntax, such as `30s` or `15m`.

| Variables | Defaults | Purpose |
|---|---|---|
| `PROXY_GATEWAY` | `rp.scrapegw.com:6060` | Upstream gateway. |
| `PROXY_USER`, `PROXY_PASS` | none, required | Gateway credentials. |
| `PROXY_USERNAME_TEMPLATE`, `PROXY_ROTATING_USERNAME_TEMPLATE` | ProxyScrape format | Username for sticky sessions and for health probes. |
| `LISTEN_ADDR`, `LOG_LEVEL` | `:8090`, `info` | Listen address and log level. |
| `ALLOWED_COUNTRIES` | `us,gb,de,fr` | Countries available for leases. |
| `SESSION_LIFETIME_MIN`, `SESSION_MAX_AGE` | `60`, `40m` | Provider lifetime and usable maximum age. |
| `SAFETY_MARGIN`, `MIN_USEFUL_LIFE` | `2m`, `5m` | Margin before the provider's expiry, and the life a session must have left after a cooldown. |
| `LEASE_TTL_DEFAULT` | `60s` | Lease duration when `ttl_sec` is not sent. |
| `SESSION_MAX_USES`, `MIN_REUSE_INTERVAL` | `30`, `10s` | Per-session request limits. |
| `COOLDOWN_CAPTCHA`, `IP_PENALTY_CAPTCHA` | `15m`, `30m` | Session cooldown and blocked-IP penalty. |
| `COOLDOWN_PROXY_ERROR`, `COOLDOWN_TIMEOUT`, `MAX_STRIKES` | `30s`, `60s`, `2` | Soft-failure policy. |
| `POOL_MAX_PER_COUNTRY` | `50` | Per-country pool ceiling. |
| `PROBE_ECHO_URL`, `HEALTH_COUNTRY` | `http://ipinfo.io/json`, `us` | Gateway health probe. |
| `PROBE_TIMEOUT`, `HEALTH_WINDOW` | `10s`, `20` | Probe timeout, and the number of measurements used for the status. |

## Sources

- ProxyScrape: [sticky sessions](https://docs.proxyscrape.com/proxies/residential/sticky-sessions), [country targeting](https://docs.proxyscrape.com/proxies/residential/country-targeting), [rate limits](https://docs.proxyscrape.com/residential-proxy-request-rate-limits), [connection limit](https://docs.proxyscrape.com/proxies/what-is-the-connection-limit-of-the-proxies), [availability](https://docs.proxyscrape.com/proxies/are-the-proxies-always-online.md).
- Google: [Unusual traffic](https://support.google.com/websearch/answer/86640?hl=en).
