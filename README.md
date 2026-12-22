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

```bash
cp .env.example .env                 # then fill in PROXY_USER / PROXY_PASS; compose will not start without them
docker compose up -d --build         # or: make up
```

`docker compose up` picks up `docker-compose.override.yml`, which is the dev setup:

- `api/`, `worker/`, `proxy/`, and `dashboard/` are mounted into the containers, so edits show up immediately;
- what the containers install appears locally for the IDE: `api/vendor`, `dashboard/node_modules`, `worker/.venv`;
- API: `APP_ENV=local`, Xdebug. Next.js runs `next dev` with hot reload. Go runs with `go run`; after edits, `docker compose restart proxy`. For the worker, `docker compose restart worker`.

The first start takes longer: `composer install`, `npm install`, `pip install` into `.venv`, and the Go compile.

A production-like run (code baked into the images, no override): `make prod` or `docker compose -f docker-compose.yml up -d --build`. It still creates the demo user and the demo API key, so it is not ready to be exposed to the internet as is.

The root `.env` reaches only the variables that `docker-compose.yml` names: `PROXY_USER`, `PROXY_PASS`, `WORKER_CONCURRENCY`, `LOG_LEVEL`, `DEMO_API_KEY`, `APP_KEY`, `XDEBUG_MODE` (dev only), and the ports below. To change any other setting, add it to `environment` of that service.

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

## Tests

`make test` runs all three:

```bash
(cd proxy && go test -race ./...)                          # Go; needs Go 1.23+ on the host
docker compose run --rm --no-deps worker pytest -q         # worker; dev setup only
docker compose exec api php artisan test                   # Laravel; dev setup only, needs the stack running
```

The Laravel tests use in-memory SQLite, so they do not touch the Postgres data. `api/phpunit.xml` overrides the container's database settings, and `api/tests/TestCase.php` stops the run if any other database is configured.

## Scalability

**How it scales**

- *More traffic:* the API is stateless, so replicas can run behind a load balancer. Each waiting search holds one PHP process, 16 per replica. Successful results are cached for 10 minutes.
- *More workers:* `docker compose up -d --scale worker=4`. Workers share one Redis stream and need no other coordination. Each runs `WORKER_CONCURRENCY` searches at once (4 by default).
- *More sessions:* a session is only an ID in the proxy username, so Go creates them on demand, up to `POOL_MAX_PER_COUNTRY` (50). The Go service keeps its state in memory and runs as a single replica.

**How it stays easy to maintain**

- The services meet at two contracts, JSON in Redis and the Go HTTP API, so each one can be changed or replaced alone.
- Workers report facts and Go decides on penalties, so those rules live in one place.
- The parser relies on page structure rather than CSS class names where it can, writes `parser_version` into each result, and is tested on saved pages.

**How the API stays up when sessions or scrapers fail**

- A failed attempt is retried with another session, up to three attempts within the client's timeout.
- Blocked sessions cool down or retire, and their exit IPs are avoided for 30 minutes.
- When the gateway is down, Go refuses leases at once and lets one trial through every 10 seconds.
- A search held by a crashed worker is taken over by another one about 10 seconds later, if the client's timeout still allows an attempt.
- A session held by a crashed worker is released when its lease expires.
- Once a search is accepted, the client gets a result or a clear error within its timeout plus about 2 seconds: 502, 503 with `Retry-After`, or 504. Cached searches and history keep working without workers or proxies.

The bottlenecks, and what is not done yet, are in [docs/SCALING.md](docs/SCALING.md).

## Documentation

- [docs/](docs/README.md) — architecture, request path, Redis keys, resilience; by folder: api, worker, proxy, dashboard.
- [docs/URLS.md](docs/URLS.md) — which addresses and ports do what.
- [docs/SCALING.md](docs/SCALING.md) — bottlenecks and what has been done for scaling.
- [docs/FLOW.md](docs/FLOW.md) — Go service: lease/report, penalties, checks, configuration.
- [docs/SESSION_STATES.md](docs/SESSION_STATES.md) — the states of a proxy session.
