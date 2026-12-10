.PHONY: up down logs fmt lint test test-unit test-integration run-local dashboard seed test-frontend worker-logs flaky worker-normal kill-worker loadtest loadtest-quick

up: ## Start everything: dashboard http://localhost:8088, API :8080, worker, Postgres
	docker compose up --build -d
	@echo "Dashboard: http://localhost:8088 (or WEB_PORT)  dev token: dev-merchant-token"

down: ## Stop everything (keeps the database volume)
	docker compose down

logs:
	docker compose logs -f api

fmt:
	cd backend && gofmt -w .

lint:
	cd backend && test -z "$$(gofmt -l .)" && go vet ./...

test-unit: ## Fast tests, no Docker needed
	cd backend && go test -race -count=1 ./internal/...

test-integration: ## Real Postgres via Testcontainers (Docker required)
	cd backend && go test -race -count=1 -v ./tests/...

test: lint test-unit test-integration test-frontend

run-local: ## Run the API on the host against the compose Postgres
	cd backend && DATABASE_URL="postgres://orders:orders-dev-password@localhost:5432/orders?sslmode=disable" \
		DEV_MERCHANT_TOKEN=dev-merchant-token go run ./cmd/api

dashboard: ## Vite dev server with hot reload on http://localhost:5173 (needs `make up` for the API)
	cd frontend && npm install && npm run dev

seed: ## Demo menu + orders in every status
	./scripts/seed-demo.sh

test-frontend:
	cd frontend && npx tsc -b && npm run lint && npm test

worker-logs:
	docker compose logs -f worker

flaky: ## Demo: notification service fails 30% of deliveries (watch retries on the Events page)
	SINK_FAILURE_RATE=0.3 docker compose up -d worker

worker-normal: ## Demo: healthy notification service again
	docker compose up -d worker

kill-worker: ## Demo: hard-kill the worker; events wait safely in the outbox
	docker compose kill -s SIGKILL worker

loadtest: ## k6 benchmark set (~8 min): mixed 10/25/50 VUs, 50/100 RPS, hot product; needs `make up`
	RUN=bench-$$(date +%Y%m%d-%H%M) ./loadtest/run.sh all

loadtest-quick: ## 15-second version of one mixed run, for a quick sanity check
	DURATION=15s ./loadtest/run.sh mixed 10
