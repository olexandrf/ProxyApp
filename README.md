# Google SERP API

The API takes a search query and returns the Google SERP as JSON. The dashboard shows the system working in real time.

## Architecture

```
Client ──API key──▶ Laravel API ──jobs / results via Redis──▶ Python workers ──Chromium through a proxy session──▶ Google
                        ▲                                          │
Next.js dashboard ──────┘                                          └──lease / report over HTTP──▶ Go proxy-service
```

- **Laravel** (`api/`) serves the public API and the dashboard backend, and is the only part that uses Postgres.
- **Python workers** (`worker/`) open Google in headless Chromium, parse the page, detect blocks, and retry with another session.
- **Go proxy-service** (`proxy/`) creates proxy sessions, rotates them, puts bad ones on cooldown, and checks the gateway. Google traffic does not pass through it.
- **Next.js** (`dashboard/`) shows searches, results, workers, and proxy health, refreshed by polling.

The full diagram, the path of one request, and the Redis keys are in [docs/README.md](docs/README.md).

## Running in Docker

You need Docker with Compose v2 and about 4 GB of memory for Docker. Nothing else is required to run the stack.

```bash
cp .env.example .env                 # then fill in PROXY_USER / PROXY_PASS (the ProxyScrape credentials)
make up                              # checks the setup, starts everything, waits until it is healthy
```

`make up` first runs `./scripts/preflight.sh` (also available as `make preflight`). It checks that Docker is running and has enough memory, that `.env` has the proxy credentials, that ports 3000, 8000, 18090, and 5432 are free, and that the credentials work with one small request through the gateway. It also creates `.env` from `.env.example` if it is missing. Each problem comes with what to do about it, and nothing starts until they are fixed. `SKIP_PROXY_CHECK=1 make up` skips the gateway request. Without `make`: `./scripts/preflight.sh && docker compose up -d --build --wait`.

`docker compose up` picks up `docker-compose.override.yml`, which is the dev setup:

- `api/`, `worker/`, `proxy/`, and `dashboard/` are mounted into the containers, so edits show up immediately;
- what the containers install appears locally for the IDE: `api/vendor`, `dashboard/node_modules`, `worker/.venv`;
- API: `APP_ENV=local`, Xdebug. Next.js runs `next dev` with hot reload. Go runs with `go run`; after edits, `docker compose restart proxy`. For the worker, `docker compose restart worker`.

The first start takes longer: `composer install`, `npm install`, `pip install` into `.venv`, and the Go compile.

A production-like run (code baked into the images, no override): `make prod` or `docker compose -f docker-compose.yml up -d --build`. It still creates the demo user and the demo API key, so it is not ready to be exposed to the internet as is.

The root `.env` reaches only the variables that `docker-compose.yml` names: `PROXY_USER`, `PROXY_PASS`, `WORKER_CONCURRENCY`, `POOL_MAX_PER_COUNTRY`, `LOG_LEVEL`, `DEMO_API_KEY`, `APP_KEY`, `XDEBUG_MODE` (dev only), and the ports below. To change any other setting, add it to `environment` of that service.

| Service | Address | Port in `.env` |
|---|---|---|
| Dashboard | http://localhost:3000 — `demo@example.com` / `password` (seed user) | `WEB_HOST_PORT` |
| API | http://localhost:8000 — key `sk_test_demo_key_change_me_000000000000` | `API_HOST_PORT` |
| Go proxy-service | http://localhost:18090, this machine only (8090 inside the network) | `PROXY_HOST_PORT` |
| Postgres | 127.0.0.1:5432 | — |

Redis is not published. What answers on each address is described in [docs/URLS.md](docs/URLS.md).

More workers: `docker compose up -d --scale worker=4`. Stop and delete all data, including the database: `make down`.

### Xdebug (api)

The API dev image includes Xdebug 3. It connects to the host on port 9003 and turns on only when triggered by `XDEBUG_TRIGGER=1` (a cookie, a query parameter, or an environment variable for the CLI), so ordinary requests stay fast. PhpStorm needs a server named `serp-api` (host `localhost`, port `8000`) and a path mapping of `api/` → `/app`. To turn it off: set `XDEBUG_MODE=off` in `.env` and run `docker compose up -d api`.

## Quick check of the happy paths

All checks in one command (`curl` and `jq` required):

```bash
./scripts/check.sh                   # or: make check
```

The search checks go to the real Google and use proxy traffic. Two of them depend on what Google returns: "extras" needs ads, People also ask, and related searches on the same page, and "no results" needs a query with no matches. They can fail while the system works.

The same checks by hand:

```bash
KEY=sk_test_demo_key_change_me_000000000000

# search: organic results, plus ads, PAA and related searches when Google shows them
curl -s 'localhost:8000/api/search?q=coffee+grinder&country=us' -H "X-API-Key: $KEY" | jq '.search_metadata, .organic_results[0]'

# the same query again → "cached": true
curl -s 'localhost:8000/api/search?q=coffee+grinder&country=us' -H "X-API-Key: $KEY" | jq .search_metadata.cached

# a query with no matches → 200, status "empty" (if Google finds something, status is "success")
curl -s 'localhost:8000/api/search?q=nothingfound' -H "X-API-Key: $KEY" | jq .search_metadata.status
```

In the dashboard: Playground → Search, then Overview (feed, metrics) and Proxy & sessions (pool, gateway health, session list).

## Known limitations

**About half of the attempts through the provided proxy get a captcha.** The retries hide most of it: after the browser fixes on 2026-12-23, 19 of 20 API searches succeeded (US queries). That took 37 attempts: 19 returned results and 18 hit a captcha. Before those fixes, every attempt was blocked.

| Client | Route | Captcha |
|---|---|---|
| Regular desktop Chrome | through the proxy | 8 of 10 (2026-12-22) |
| Worker Chromium, default headless shell | through the proxy | 10 of 10 (2026-12-22) |
| Worker Chromium, new headless mode, matched to the exit country | through the proxy | 18 of 37 (2026-12-23) |
| Regular desktop Chrome | direct, home connection | 0 of 5 (2026-12-22) |

The default headless browser gave itself away (`HeadlessChrome` in the user agent, `navigator.webdriver`, UTC time zone). The worker now runs Chromium's new headless mode, with the locale, time zone, and screen of a visitor from the proxy country (`worker/serp_worker/fetch/browser.py`). The rest of the blocks come from the exit IPs: even a regular Chrome is blocked through this proxy. So `make check` can still fail on a bad run. A blocked attempt is reported to Go, the session cools down or retires, the exit IP is avoided for 30 minutes, and the next attempt uses another session. When all three attempts are blocked, the client gets a clear 502 `upstream_blocked` within its timeout.

**Google hides the address of ordinary web results.** In current results pages, a result links to `https://www.google.com/goto?url=<token>`, and the token is encrypted. That link leads to the site, but the full address is not on the page. The parser returns what can be known (`link_source` says which case it is):

- Videos keep their address in the page, so they get the real link (`data_curl`), for example `https://www.youtube.com/watch?v=…`.
- Web results keep the Google link (`goto_encoded`), plus `domain` and Google's breadcrumb in `displayed_link`, for example `runrepeat.com` and `https://runrepeat.com › guides › best-running-shoes`.
- Forum results (Reddit, Quora) show a comment count instead of an address, so only `source` (`Reddit · r/coffee`) identifies them.
- Ads have their real address in the page (`data-pcu`), so their `link` points to the advertiser.

Following each `/goto` link through the same proxy session may reveal the address as a redirect. That is not tested yet, and it would cost one more request per result.

What would help most, in order: a second proxy provider behind the same lease interface, a hybrid HTTP mode that sends fewer browser requests per IP, and closer browser fingerprinting. See [docs/SCALING.md](docs/SCALING.md).

Other gaps, also listed in SCALING.md:

- Search is synchronous. `GET /api/searches/{id}` exists, but there is no async submit.
- A job taken by a worker that then crashes is lost, and the client gets 504. A plain Redis list has no acknowledgement.
- The Go proxy-service keeps its state in memory, so it runs as a single replica.

## Design decisions

- **A separate Go service owns the proxy pool.** Workers come and go, but session state, penalties, burned IPs, and the gateway circuit breaker have to be shared and consistent. One process with in-memory state and a mutex is the simplest correct choice, and the HTTP lease/report contract lets that state move to Redis later without changing the workers. Workers report facts (`captcha`, `timeout`, …) and Go decides what they mean, so the block policy lives in one place. Google traffic does not pass through Go, so it is not on the data path.
- **Python with headless Chromium, not plain HTTP.** Google answers clients without JavaScript with an `enablejs` interstitial, and the result markup is rendered by scripts. A real browser is the most reliable option, and Playwright is the most mature way to drive one from Python. It costs memory and CPU, so the worker blocks images, fonts, and media, keeps one Chromium per process, and stores cookies per session. A hybrid mode (browser only to warm up a session, then HTTP) is the next step.
- **A synchronous API over Redis.** The client makes one call and gets the SERP back, which is what the task asks for and the easiest to use. Laravel pushes a job to a Redis list and `BLPOP`s its result key, so the API itself stays stateless and can scale horizontally. The cost is one PHP process per waiting search, which is the reason for Octane or an async mode at higher load.
- **Laravel for the API, with Postgres.** Auth, API keys, rate limits, validation, and request history are ordinary web-app work, and Laravel covers them out of the box. Only Laravel touches Postgres. Workers and Go meet the rest of the system through Redis and HTTP, so each part can be replaced on its own.
- **Next.js dashboard as a BFF.** The browser never sees the Sanctum token or the API key. Next.js route handlers call Laravel on the server. Polling instead of websockets keeps it simple at this scale.
- **Errors clients can act on.** Every failure maps to one JSON format and a status code: 502 when Google blocked or the parser failed, 503 with `Retry-After` when no proxy is available, 504 on timeout. A client can tell "retry later" from "this query is broken".

## Tests

`make test` runs all three:

```bash
(cd proxy && go test -race -count=1 -v ./internal/...)     # Go; needs Go 1.23+ on the host
docker compose run --rm --no-deps worker pytest -q         # worker; dev setup only
docker compose exec api php artisan test                   # Laravel; dev setup only, needs the stack running
```

The Laravel tests use in-memory SQLite, so they do not touch the Postgres data. `api/phpunit.xml` overrides the container's database settings, and `api/tests/TestCase.php` stops the run if any other database is configured.

## Scalability

**How it scales**

- *More traffic:* the API is stateless, so replicas can run behind a load balancer. Each waiting search holds one PHP process, 16 per replica. Successful results are cached for 10 minutes.
- *More workers:* `docker compose up -d --scale worker=4`. Workers share one Redis queue and need no other coordination. Each runs `WORKER_CONCURRENCY` searches at once (4 by default).
- *More sessions:* a session is only an ID in the proxy username, so Go creates them on demand, up to `POOL_MAX_PER_COUNTRY` (50). The Go service keeps its state in memory and runs as a single replica.

**How it stays easy to maintain**

- The services meet at two contracts, JSON in Redis and the Go HTTP API, so each one can be changed or replaced alone.
- Workers report facts and Go decides on penalties, so those rules live in one place.
- The parser relies on page structure rather than CSS class names where it can, writes `parser_version` into each result, and is tested on saved pages.

**How the API stays up when sessions or scrapers fail**

- A failed attempt is retried with another session, up to three attempts within the client's timeout.
- Blocked sessions cool down or retire, and their exit IPs are avoided for 30 minutes.
- When the gateway is down, Go refuses leases at once and lets one trial through every 10 seconds.
- A session held by a crashed worker is released when its lease expires.
- Once a search is accepted, the client gets a result or a clear error within its timeout plus about 2 seconds: 502, 503 with `Retry-After`, or 504. Cached searches and history keep working without workers or proxies.

The bottlenecks, and what is not done yet, are in [docs/SCALING.md](docs/SCALING.md).

## Documentation

- [docs/](docs/README.md) — architecture, request path, Redis keys, resilience; by folder: api, worker, proxy, dashboard.
- [docs/URLS.md](docs/URLS.md) — which addresses and ports do what.
- [docs/SCALING.md](docs/SCALING.md) — bottlenecks and what has been done for scaling.
- [docs/FLOW.md](docs/FLOW.md) — Go service: lease/report, penalties, checks, configuration.
- [docs/SESSION_STATES.md](docs/SESSION_STATES.md) — the states of a proxy session.
