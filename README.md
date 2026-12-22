# Google SERP API

The API takes a search query and returns the Google SERP as JSON. The dashboard shows the system working in real time.

Parts: Laravel API → Redis → Python workers → Go proxy-service → residential proxies → Google, plus a Next.js dashboard. Each part is described in [docs/](docs/README.md).

## Running in Docker

```bash
cp .env.example .env                 # PROXY_USER / PROXY_PASS from the proxy provider
docker compose up -d --build         # or: make up
```

`docker compose up` picks up `docker-compose.override.yml`, which is the dev setup:

- `api/`, `worker/`, `proxy/`, and `dashboard/` are mounted into the containers, so edits show up immediately;
- what the containers install appears locally for the IDE: `api/vendor`, `dashboard/node_modules`, `worker/.venv`;
- API: `APP_ENV=local`, Xdebug. Next.js runs `next dev` with hot reload. Go runs with `go run`; after edits, `docker compose restart proxy`. For the worker, `docker compose restart worker`.

The first start takes longer: `composer install`, `npm install`, `pip install` into `.venv`, and the Go compile.

A production-like run (code baked into the images, no override): `make prod` or `docker compose -f docker-compose.yml up -d --build`.

| Service | Address | Port in `.env` |
|---|---|---|
| Dashboard | http://localhost:3000 — `demo@example.com` / `password` (seed user) | `WEB_HOST_PORT` |
| API | http://localhost:8000 — key `sk_test_demo_key_change_me_000000000000` | `API_HOST_PORT` |
| Go proxy-service | http://localhost:18090 (8090 inside the network) | `PROXY_HOST_PORT` |
| Postgres | 127.0.0.1:5432 | — |

Redis is not published. What answers on each address is described in [docs/urls.md](docs/URLS).

More workers: `docker compose up -d --scale worker=4`. Stop and delete data: `make down`.

### Xdebug (api)

The API dev image includes Xdebug 3. It connects to the host on port 9003 and turns on only when triggered by `XDEBUG_TRIGGER=1` (a cookie, a query parameter, or an environment variable for the CLI), so ordinary requests stay fast. PhpStorm needs a server named `serp-api` (host `localhost`, port `8000`) and a path mapping of `api/` → `/app`. To turn it off: set `XDEBUG_MODE=off` in `.env` and run `docker compose up -d api`.

## Quick check of the happy paths

All checks in one command (`curl` and `jq` required):

```bash
./scripts/check.sh                   # or: make check
```

The same checks by hand:

```bash
KEY=sk_test_demo_key_change_me_000000000000

# search: organic, ads, PAA, related
curl -s 'localhost:8000/api/search?q=coffee+grinder&country=us' -H "X-API-Key: $KEY" | jq '.search_metadata, .organic_results[0]'

# the same query again → "cached": true
curl -s 'localhost:8000/api/search?q=coffee+grinder&country=us' -H "X-API-Key: $KEY" | jq .search_metadata.cached

# empty SERP → 200, status "empty"
curl -s 'localhost:8000/api/search?q=nothingfound' -H "X-API-Key: $KEY" | jq .search_metadata.status
```

In the dashboard: Playground → Search, then Overview (feed, metrics) and Proxy & sessions (pool, health, check settings).

## Tests

```bash
make test        # Go (go test -race), worker (pytest in the container), Laravel (php artisan test)
```

## Documentation

- [docs/](docs/README.md) — architecture, request path, Redis keys, resilience; by folder: api, worker, proxy, dashboard.
- [docs/urls.md](docs/URLS) — which addresses and ports do what.
- [docs/scaling.md](docs/SCALING) — bottlenecks and what has been done for scaling.
- [proxy/docs/FLOW.md](proxy/docs/FLOW.md) — Go service: lease/report, penalties, checks.
- [proxy/docs/DECISIONS.md](proxy/docs/DECISIONS.md) — why the system is built this way.
