# API and dashboard backend (Laravel)

**Responsible for:** the public SERP API keyed by API key, recording every request, the cache, and the dashboard backend (login, keys, feed, metrics, proxy panel).

## Stack
Laravel 13, PHP 8.5, Postgres 16, Redis (predis), Sanctum (dashboard tokens).

## Main flow of `GET /api/search`
1. The key arrives in the `X-API-Key` header or `Authorization: Bearer`. Only its SHA-256 is stored, and the key is looked up by that hash (`AuthenticateApiKey`). A revoked key gets 403, and exceeding the limit of 60 requests per minute gets 429.
2. Validation: `q` (required), `country` ∈ us,gb,de,fr, `hl`, `page` 1–10, `timeout` 5–60 s, `no_cache`.
3. Laravel looks in the cache `serp:cache:{sha1}`. On a hit it records the request with `cache_hit=true` and responds immediately.
4. Otherwise a `search_requests` row is created with status `pending`, the job is enqueued (`XADD serp:jobs:stream`), and Laravel waits for the result (`BLPOP serp:result:{id}`) until the client's timeout plus 2 seconds.
5. When the result arrives, Laravel stores the attempts and the SERP, caches the success, and responds. If there is no result by then, the client gets 504. With `no_cache` the cache is neither read nor written.

## Contracts
**200 response**
```json
{"search_metadata": {"id","status":"success|empty","total_time_ms","cached","attempts","session_id","fetch_mode","created_at"},
 "search_parameters": {"q","country","hl","page"},
 "organic_results": [{"position","title","link","displayed_link","link_source","snippet"}],
 "ads": [{"position","title","link","displayed_link","description"}],
 "related_questions": [{"question"}], "related_searches": [{"query","link"}]}
```
**Errors:** `{"error":{"code","message","request_id"}}` — 401 `unauthenticated|invalid_api_key`, 403 `api_key_revoked`, 404 `not_found` (`/api/searches/{id}`), 422 `validation_failed` (also has `fields`), 429 `rate_limited`, 502 `upstream_blocked|parse_error|internal_error`, 503 `proxy_unavailable`, 504 `timeout`.

**Redis job (field `job` of an entry in the stream `serp:jobs:stream`):** `{"id","q","gl","hl","page","deadline_at","enqueued_at"}`. The result is described in [worker](../worker/README.md).

## Dashboard endpoints (`/api/dashboard/*`, Sanctum Bearer)
Login, keys, the request feed, metrics, workers, playground, and three `proxy/*` addresses that Laravel forwards to Go. The full list with descriptions is in [URLS.md](../URLS.md).

## Code
- `SearchParamsRequest` validates the parameters and builds `SearchParams`.
- `SearchService` runs the request end to end and returns a `SearchOutcome` (request, HTTP status, body); `SearchPresenter` builds the body.
- Dashboard controllers are split by area: `AuthController`, `ApiKeyController`, `SearchHistoryController`, `StatsController`, `ProxyController`, `PlaygroundController`.
- Code style is Laravel Pint (`pint.json`, `declare(strict_types=1)` everywhere): `composer lint` checks, `composer format` fixes.

## Data
`api_keys`, `search_requests` (query, status, latency, attempts, session, mode, cache), `search_attempts` (session, exit IP, mode, outcome, HTTP, latency, bytes), `search_results` (SERP JSON).
