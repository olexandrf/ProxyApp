.PHONY: up prod down logs test check
up:      ## dev: bind-mounted code, Xdebug (docker-compose.yml + docker-compose.override.yml)
	docker compose up -d --build
prod:    ## production-like: code baked into images, no override
	docker compose -f docker-compose.yml up -d --build
down:
	docker compose down -v
logs:
	docker compose logs -f api worker proxy
check:   ## positive-case checks against the running stack
	./scripts/check.sh
test:
	cd proxy && go test -race -count=1 -v ./internal/...
	docker compose run --rm --no-deps worker pytest -q
	docker compose exec api php artisan test
