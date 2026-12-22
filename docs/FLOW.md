# Go Proxy Service: Sessions, Leases, Reports, and Checks

This document describes the implemented behavior of the Go service: it issues residential
proxy sessions, applies cooldowns and retirement rules, and observes the shared gateway.
[DECISIONS.md](DECISIONS.md) explains the design choices.

## Request Flow

The Laravel API queues a search job in Redis. A worker takes it, requests a lease from the
Go service, fetches Google through the returned `proxy_url`, reports the outcome, and puts
the parsed result back in Redis. Laravel persists the request and attempts, then responds
to the client.

1. Go is not in the traffic path. It returns `proxy_url` and receives reports. Existing
   requests continue if it fails; new leases return 503.
2. Each retry uses a new lease. Workers pass failed sessions in `exclude_sessions`.
3. Workers report every attempt, including success. A missing report is released by lease
   expiry.
4. Workers report facts; Go applies the centralized penalty policy.

## HTTP API

The service is internal to the Docker network and has no authentication. Responses are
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

`outcome` and `latency_ms` are required. Optional fields record HTTP status, short detail,
mode, bytes, and a worker-observed IP. `keep_lease` is only for a client that must retry
the same session after `js_challenge`.

| Outcome | Session action |
|---|---|
| `ok`, `empty` | Release and reset strikes. |
| `captcha` | Penalize IP; cooldown or retire the session. |
| `js_challenge` | Keep the lease only when `keep_lease` is true; otherwise release it. |
| `consent`, `google_5xx`, `parse_failed`, `unused`, `proxy_auth` | Release without penalty. |
| `proxy_error`, `timeout` | Short cooldown unless the gateway is already down. |
| `geo_mismatch` | Retire immediately. |

Reports are idempotent for ten minutes. A repeated report returns the saved response with
`duplicate: true`. A late report returns `lease: "expired"`; its penalty is recorded but
does not release a newer lease.

### Read Endpoints

- `GET /v1/sessions?state=&country=&limit=` returns session state, reason, IP, lifetime,
  counters, lease holder, p50 latency, and bytes. `proxy_url` is never listed.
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
| Second captcha | Retire as `captcha_repeat`. |
| More than `MAX_STRIKES` soft failures | Retire as `strikes`. |
| Enough remaining lifetime | Enter `cooling`. |
| Otherwise | Retire as `short_life`. |

Captcha also penalizes the observed exit IP for `IP_PENALTY_CAPTCHA`. The same provider IP
may appear under another session, so it is avoided separately from session cooldown.

## Gateway Health

Health combines worker reports with active probes through a rotating, non-session proxy:

- Probe at startup and every minute.
- Probe immediately after `proxy_error`, `proxy_auth`, or `timeout`, except within ten
  seconds of a prior probe.
- Re-probe every 30 seconds while the endpoint is down.

`healthy` requires at least 90% success; `degraded` is 50–90% success or p95 over five
seconds; `down` is below 50%, three consecutive failures, or exhausted traffic. Three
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

The maintenance loop runs every few seconds, expires leases, completes cooldowns, retires
aged or exhausted sessions, and prunes old IP and lease records. Retired sessions remain
visible for 30 minutes. The default pool limit is 50 sessions per country; size it at about
1.5 × workers × `WORKER_CONCURRENCY`.

## Configuration

| Variables | Defaults | Purpose |
|---|---|---|
| `PROXY_GATEWAY`, `PROXY_USER`, `PROXY_PASS` | gateway and credentials | Upstream gateway. |
| `ALLOWED_COUNTRIES` | `us,gb,de,fr` | Countries available for leases. |
| `SESSION_LIFETIME_MIN`, `SESSION_MAX_AGE` | `60`, `40m` | Provider lifetime and usable maximum age. |
| `SESSION_MAX_USES`, `MIN_REUSE_INTERVAL` | `30`, `10s` | Per-IP request rate limits. |
| `COOLDOWN_CAPTCHA`, `IP_PENALTY_CAPTCHA` | `15m`, `30m` | Session cooldown and blocked-IP penalty. |
| `COOLDOWN_PROXY_ERROR`, `COOLDOWN_TIMEOUT`, `MAX_STRIKES` | `30s`, `60s`, `2` | Soft-failure policy. |
| `POOL_MAX_PER_COUNTRY` | `50` | Per-country pool ceiling. |
| `PROBE_ECHO_URL`, `HEALTH_COUNTRY` | `http://ipinfo.io/json`, `us` | Gateway health probe. |

## Sources

- ProxyScrape: [sticky sessions](https://docs.proxyscrape.com/proxies/residential/sticky-sessions.md), [country targeting](https://docs.proxyscrape.com/proxies/residential/country-targeting.md), [rate limits](https://docs.proxyscrape.com/residential-proxy-request-rate-limits.md), [connection limit](https://docs.proxyscrape.com/proxies/what-is-the-connection-limit-of-the-proxies.md), [availability](https://docs.proxyscrape.com/proxies/are-the-proxies-always-online.md).
- Google: [Unusual traffic](https://support.google.com/websearch/answer/86640?hl=en).
