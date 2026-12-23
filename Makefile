.PHONY: preflight up prod down logs test check urls
preflight: ## checks Docker, .env, free ports and the proxy credentials
	./scripts/preflight.sh
up: preflight ## dev: bind-mounted code, Xdebug (docker-compose.yml + docker-compose.override.yml)
	docker compose up -d --build --wait --wait-timeout 600
	@$(MAKE) --no-print-directory urls
prod: preflight ## production-like: code baked into images, no override
	docker compose -f docker-compose.yml up -d --build --wait --wait-timeout 600
	@$(MAKE) --no-print-directory urls
urls:
	@echo
	@echo "Ready:"
	@echo "  Dashboard  http://localhost:$${WEB_HOST_PORT:-3000}   demo@example.com / password"
	@echo "  API        http://localhost:$${API_HOST_PORT:-8000}   X-API-Key: sk_test_demo_key_change_me_000000000000"
	@echo "  Next: make check (end-to-end checks), make test (unit tests)"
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
