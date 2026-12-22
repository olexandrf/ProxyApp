# Scraping worker (Python)

**Responsible for:** fetching the Google SERP for a job and parsing it: organic results (position, title, URL, snippet), ads, People also ask, and related searches. It detects blocks and reports them to the Go service.

## Stack
Python 3.12, asyncio, Playwright + headless Chromium, `selectolax` (lexbor), `redis`, `httpx`.

One Chromium process runs per worker. Each attempt opens its own context in that process, with the proxy and that session's cookies, and closes the context afterwards. Images, fonts, and media are not loaded: the parser needs only the DOM, and all traffic goes through the paid proxy. If Chromium crashes, it is restarted on the next attempt.

## Job flow
1. Take a job from the stream `serp:jobs:stream` (`XREADGROUP`, consumer group `workers`), but first look for one left by a dead worker (see [Queue](#queue)); if the deadline has passed → result `expired`.
2. Up to 3 attempts, each with a different session (`exclude_sessions`):
   - `POST /v1/leases` → `proxy_url`; on 503, or if Go cannot be reached, wait `retry_after` if the deadline allows, otherwise `proxy_unavailable`. Waiting does not use up an attempt.
   - The page opens in Chromium with this session's cookie jar (`jar:{session_id}`); after `ok`/`empty`, cookies are saved whole, with domain and flags. Chromium refuses `__Secure-` cookies without them.
   - If Google shows its cookie consent page instead of results (mostly to European IPs), the worker declines optional cookies and continues on the same session. The answer is saved with the cookies.
   - `classify` → outcome.
   - `ok` → parse; 0 results with a "nothing found" marker → `empty`, otherwise `parse_failed` (HTML in `serp:raw:{id}` for 24 h).
   - `parse_failed` and `proxy_auth` end the job; any other failure moves on to the next attempt.
   - `POST /v1/leases/{id}/report` with the outcome, latency, bytes (the size of the final HTML, not the billed traffic), and the IP from the `/sorry` page.
3. `LPUSH serp:result:{id}` (TTL 120 s), and in the same transaction confirm and delete the job (`XACK`, `XDEL`). Heartbeat is `serp:workers:{id}` every 5 s. If Redis goes away, the worker keeps retrying every second and carries on when it is back.

## Queue
- A job stays pending until its result is handed over. While it runs, the worker renews its claim every 3 s (`XCLAIM ... JUSTID`), so a slow search is never given to a second worker while renewals reach Redis.
- A job nobody has renewed for 10 s belonged to a worker that died. The next free worker takes it over (`XPENDING`, `XCLAIM`). The client's deadline still applies: with no time left the result is `expired`.
- Delivery is at least once. After a Redis outage longer than 10 s a running job can be fetched twice; the client gets the first result.
- A job that was delivered 3 times without a result is given up with `internal_error`, so one page that crashes the worker cannot take them all down.
- The code is in `worker/serp_worker/job_queue.py`.

## Classification
`captcha` (`/sorry`, 429, or a captcha form), `consent` (the consent page could not be answered), `js_challenge` (`enablejs`), `proxy_error` (502, connection drop), `proxy_auth` (407), `timeout`, `google_5xx`, `ok` / `empty` / `parse_failed`. Words on the page count only when it is not a results page, because results repeat the user's query. The worker only names the outcome; Go decides whether to penalize the session. The table is in [FLOW.md](../FLOW.md#post-v1leaseslease_idreport).

If every attempt failed, the error code depends on where they failed. At least one response from Google yields `upstream_blocked` (502). If every attempt failed on the proxy side, the client gets `proxy_unavailable` (503 with `Retry-After`). If time runs out between attempts, or the last one times out with no time left, the code is `timeout` (504). An unexpected exception in the worker gives `internal_error` (502).

## Result contract
```json
{"id","status":"success|empty|failed|expired","error_code":"upstream_blocked|parse_error|proxy_unavailable|timeout|internal_error|null",
 "fetch_mode":"browser","final_session_id","total_time_ms","worker_id","parser_version","has_raw_html",
 "attempts":[{"n","session_id","exit_ip","mode","outcome","http_status","latency_ms","bytes","detail"}],
 "parsed":{"organic_results":[],"ads":[],"related_questions":[],"related_searches":[]}}
```

## Parser
The parser relies on page structure and attributes, because Google changes CSS classes. A few class names remain, mostly as fallbacks for snippets and for ad text. The address from `/goto?url=` and `/url?q=` is decoded, and the link origin is written to `link_source`: `direct`, `goto_decoded`, or `goto_encoded` when Google hides the address behind a token. An encoded link stays a Google address that leads to the site, and `displayed_link` holds what Google shows for it. The selectors are in `worker/serp_worker/parse.py`. Tests live in `worker/tests` and run against saved HTML pages.

## Settings
`WORKER_CONCURRENCY`, `MAX_ATTEMPTS`, `ATTEMPT_TIMEOUT` (seconds to load a page, default 20), `GOOGLE_BASE_URL`. Compose takes only `WORKER_CONCURRENCY` from `.env`; `MAX_ATTEMPTS` and `GOOGLE_BASE_URL` are set in `docker-compose.yml`, and `ATTEMPT_TIMEOUT` has to be added there.
