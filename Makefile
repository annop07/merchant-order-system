.PHONY: up down logs fmt lint test test-unit test-integration run-local

up: ## Start Postgres and the API
	docker compose up --build -d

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

test: lint test-unit test-integration

run-local: ## Run the API on the host against the compose Postgres
	cd backend && DATABASE_URL="postgres://orders:orders-dev-password@localhost:5432/orders?sslmode=disable" \
		DEV_MERCHANT_TOKEN=dev-merchant-token go run ./cmd/api
