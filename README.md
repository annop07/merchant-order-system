# Merchant Order Reliability System

A restaurant order-management backend built to stay **correct under concurrent requests,
client retries and partial failures**: no overselling, no duplicate orders, no
double-restocked cancellations, no lost events.

**Stack:** Go 1.26 · chi · pgx · PostgreSQL 17 · React 19 + TypeScript · TanStack Query · Tailwind CSS v4 ·
Docker Compose · Testcontainers · Vitest · GitHub Actions
(Measured performance: [docs/testing/performance-report.md](docs/testing/performance-report.md).)

![Order board: live kitchen tickets grouped by status](docs/images/board.jpg)

## What problem does it solve?

| Failure | What goes wrong | How this system prevents it | Proven by |
|---|---|---|---|
| Overselling | Two customers buy the last unit at the same moment | Atomic conditional `UPDATE ... WHERE on_hand - reserved >= q` + CHECK constraints | 100 concurrent orders vs 20 units → exactly 20 succeed |
| Duplicate orders | Client retries after a timeout | Required `Idempotency-Key`, unique per merchant, inserted *first* so concurrent duplicates wait and replay | 10 simultaneous identical requests → 1 order, stock reserved once |
| Double restock | "Cancel" pressed twice | Order row locked `FOR UPDATE` + explicit state machine | 10 concurrent cancels → 1 succeeds, stock released once |
| Illegal status jumps | `CREATED → COMPLETED` | Server-side state machine; clients send *actions*, not statuses | Full status × action matrix unit-tested |
| Lost events | Crash between DB commit and publish | Transactional outbox + worker that claims with `FOR UPDATE SKIP LOCKED` and only marks delivered after the consumer acks | Worker `SIGKILL`ed at 100/300 → after restart 300/300 delivered |
| Duplicate side effects | Worker dies after delivering but before recording it | At-least-once delivery + consumer de-duplicates by event ID | 38 redeliveries in that kill test, 0 duplicate notifications |
| Flaky downstream | Notification service down or slow | Exponential backoff with jitter, dead-letter after N attempts, re-queue from the dashboard | 50% injected failures: retries, then dead letters, never silent loss |
| Deadlocks | Multi-item orders lock rows in different orders | Rows always locked in ascending product-ID order | 60 concurrent A+B / B+A orders, all succeed |

The protections are layered on purpose: when I deleted the order-row lock to check the
tests, the concurrency test failed, *and* the conditional UPDATE plus CHECK constraint
still stopped stock from being corrupted. Details are in
[docs/testing/test-plan.md](docs/testing/test-plan.md#do-the-tests-actually-catch-bugs-mutation-check).

## Performance (measured with k6, single laptop)

| | Result |
|---|---|
| `POST /orders` at 100 new orders/s | p95 **3.6 ms**, 0 errors |
| Highest clean step | **1,600 orders/s**, p95 3.4 ms, p99 11.6 ms, 0 errors |
| Hot product: 6,000 attempts on 2,000 units | **exactly 2,000** created, 4,001 sold out |
| Correctness after every run | 0 oversold units, ledger balanced, every order and event accounted for |
| First bottleneck | the single outbox worker (~1,500 events/s); events delayed, never lost |

Method, all tables, CPU breakdown, findings and limitations (same-machine load generator, short
runs): [performance report](docs/testing/performance-report.md). Reproduce with `make loadtest`.

## Merchant dashboard

"The pass" is the counter where a kitchen hands finished plates to service. Orders appear as
tickets on a rail and move left to right.

| Page | What it does |
|---|---|
| **Board** | Live columns New → Accepted → Cooking → Ready (polls every 3 s). Ticket timers turn amber after 5 min and red after 10 min. Buttons come from the API's `allowed_actions`, and reject/cancel ask for a reason. |
| **Products** | Menu and stock. Each bar shows on-hand vs. reserved. Stock adjustments with a reason, and an on-sale toggle. |
| **History** | All orders with cursor pagination ("load older"), status filters, revenue and per-status counts. Rows expand to show details. |
| **Events** | The outbox pipeline live: waiting → worker → delivered, retries, dead letters (with re-queue), delivery lag p50/p95, duplicates absorbed. Kill the worker and watch the backlog wait safely, then drain. |
| **Simulator** | Plays the customer app: build an order, see the raw API answer, and **retry the same request** to watch idempotency work. Also has two *reliability drills*: **rush hour** (N parallel orders against limited stock) and **duplicate storm** (10× one Idempotency-Key). |

![Event pipeline: outbox, worker and notification service](docs/images/events.jpg)

<p>
  <img src="docs/images/products.jpg" width="49%" alt="Products and stock" />
  <img src="docs/images/simulator.jpg" width="49%" alt="Order simulator" />
</p>

The dashboard keeps **no business rules of its own**: it shows whatever actions the API allows and
surfaces API errors (with code and request ID) as toasts. A client-side hint such as "stock would
go below reserved" is only a hint, and the server's answer wins. Design notes are in
[docs/architecture/frontend.md](docs/architecture/frontend.md).

## Order lifecycle

```mermaid
stateDiagram-v2
    [*] --> CREATED: place order (reserve stock)
    CREATED --> ACCEPTED: accept
    CREATED --> REJECTED: reject (release stock)
    CREATED --> CANCELLED: cancel (release stock)
    ACCEPTED --> PREPARING: start-preparation (consume stock)
    ACCEPTED --> CANCELLED: cancel (release stock)
    PREPARING --> READY: mark-ready
    READY --> COMPLETED: complete
    COMPLETED --> [*]
    REJECTED --> [*]
    CANCELLED --> [*]
```

Why stock is reserved at order time and consumed when cooking starts:
[ADR-004](docs/decisions/ADR-004-inventory-reservation-timing.md).

## Quick start

Requirements: Docker. (Go and Node are only needed to run tests or develop outside Docker.)

```bash
make up            # Postgres + API + outbox worker + dashboard, all in Docker
make seed          # optional: demo menu + orders in every status
```

Open **http://localhost:8088** and log in with the development token `dev-merchant-token`
(a demo merchant `00000000-0000-0000-0000-000000000001` is created with it). The API is also
reachable directly on http://localhost:8080. For frontend work with hot reload, use `make dashboard`
(Vite on :5173).

Deploying to a server (production override, secrets, TLS, backups): [docs/deployment.md](docs/deployment.md).

```bash
TOKEN="Authorization: Bearer dev-merchant-token"

# 1. Merchant adds a product with 5 in stock (prices are in satang: 6500 = 65.00 THB)
curl -s -X POST localhost:8080/api/v1/products -H "$TOKEN" -H 'Content-Type: application/json' \
  -d '{"sku":"KAPRAO","name":"Pad Kra Pao","price_satang":6500,"initial_stock":5}'

# 2. Customer places an order (run it twice: the second call returns the same order)
curl -s -i -X POST localhost:8080/api/v1/orders -H 'Idempotency-Key: demo-1' -H 'Content-Type: application/json' \
  -d '{"merchant_id":"00000000-0000-0000-0000-000000000001","customer_name":"Somchai",
       "items":[{"product_id":"<product id>","quantity":2}]}'

# 3. Merchant moves it through the lifecycle
curl -s -X POST localhost:8080/api/v1/orders/<order id>/accept -H "$TOKEN"
curl -s -X POST localhost:8080/api/v1/orders/<order id>/complete -H "$TOKEN"   # 409 INVALID_STATE_TRANSITION
```

Full API: [docs/api/openapi.yaml](docs/api/openapi.yaml) (open it in https://editor.swagger.io).

### Break it on purpose

```bash
make kill-worker     # SIGKILL the worker: orders keep working, events wait in the outbox
make up              # bring it back: the backlog drains, nothing lost
make flaky           # notification service fails 30% of calls: watch retries on the Events page
make worker-normal
```

## Tests

```bash
make test-unit          # state machine, validation, hashing (no Docker)
make test-integration   # real Postgres via Testcontainers, with -race
make test-frontend      # typecheck, lint, Vitest (money parsing, timers, API error mapping)
make loadtest           # k6 benchmark set in Docker + post-run correctness checks (~8 min)
```

## Project structure

```
backend/
  cmd/api/               entry point: config, migrations, HTTP server, graceful shutdown
  cmd/worker/            outbox worker entry point (same Docker image, different entrypoint)
  internal/
    orders/              state machine, idempotent creation, transitions, history, stats
    inventory/           the ONLY code that changes stock (reserve/release/consume/adjust)
    products/            catalogue
    events/              transactional outbox writer (same transaction as the change)
    outbox/              outbox worker: claim, deliver, retry/backoff, dead-letter; admin API
    notify/              mock notification service (idempotent consumer, failure injection)
    auth/                bearer-token middleware
    server/              router + middleware wiring
    platform/            config, database (tx, migrations), apperr, httpx, validate
  migrations/            SQL schema (embedded into the binary)
  tests/                 integration, concurrency and API tests
frontend/
  Dockerfile             Node build -> nginx (static files + /api proxy, security headers)
  nginx.conf.template    + nginx-security-headers.conf
  src/api/               typed API client, TanStack Query hooks
  src/pages/             Board, Products, History, Events, Simulator, Login
  src/components/        Ticket, Layout, dialogs, toasts
  src/lib/               money/time formatting, status metadata
loadtest/                k6 scripts (mixed, rate, hot, step), run.sh with SQL checks, report.mjs
scripts/seed-demo.sh     demo data
docker-compose.yml       local stack: web :8088, api :8080, postgres :5432, worker
docker-compose.prod.yml  production override: only nginx exposed, secrets required
docs/
  requirements.md        problem, users, FR/NFR, business rules
  architecture/          overview + sequence diagrams, database/ERD
  architecture/events.md event catalogue, lifecycle, guarantees, worker config
  architecture/frontend.md dashboard design
  decisions/             ADR-001 … ADR-009
  api/openapi.yaml
  testing/               test plan, performance report
  deployment.md          run locally, configuration, single-server production checklist
```

**Reading order for reviewers:** `orders/statemachine.go` → `inventory/inventory.go` →
`orders/service.go` (`Create`, `Transition`) → `tests/concurrency_test.go`.

## Key design decisions

| ADR | Decision |
|---|---|
| [001](docs/decisions/ADR-001-modular-monolith.md) | Modular monolith: one ACID transaction beats a distributed saga at this size |
| [002](docs/decisions/ADR-002-postgresql.md) | PostgreSQL only; Redis deferred until a measured need (avoid a second source of truth for stock) |
| [003](docs/decisions/ADR-003-go-chi-pgx.md) | chi + pgx with handwritten SQL: the SQL *is* the correctness logic |
| [004](docs/decisions/ADR-004-inventory-reservation-timing.md) | Reserve on create, consume on start-preparation, no cancel after cooking starts |
| [005](docs/decisions/ADR-005-concurrency-control.md) | Conditional UPDATE for stock, `FOR UPDATE` for order transitions, ordered locking |
| [006](docs/decisions/ADR-006-idempotency.md) | Idempotency key + request hash on the order row |
| [007](docs/decisions/ADR-007-transactional-outbox.md) | Transactional outbox, at-least-once delivery, idempotent consumers |
| [008](docs/decisions/ADR-008-merchant-api-token-auth.md) | Hashed merchant API tokens for v1 |
| [009](docs/decisions/ADR-009-outbox-worker.md) | Outbox worker: SKIP LOCKED claims, per-order ordering, backoff with jitter, dead letters |

## Roadmap

- [x] **Week 1:** requirements, business rules, ERD, state machine, OpenAPI, ADRs
- [x] **Week 2:** Go backend, migrations, products, orders, inventory transactions, idempotency, outbox writes, concurrency tests, CI
- [x] **Week 3:** React + TypeScript merchant dashboard, customer simulator with live reliability drills
- [x] **Week 4:** outbox worker (`FOR UPDATE SKIP LOCKED`, per-order ordering, backoff with jitter, dead letters), idempotent consumer, crash/restart tests, Events page
- [x] **Week 5 (part 1):** k6 load tests (mixed 10/25/50 VUs, 50/100 RPS, hot product, step test to 2,000/s) with post-run correctness checks; performance report; independent code review and fixes
- [x] **Week 5 (part 2a):** Docker deployment setup: dashboard served by nginx in Compose (security headers, client-IP handling), production override, [deployment guide](docs/deployment.md)
- [ ] **Week 5 (part 2b):** optimization from the findings (outbox worker throughput, `EXPLAIN ANALYZE` on a ~200k-order dataset), deploy to a real server, demo video

## Known limitations

- Orders nobody answers keep their reservation until rejected/cancelled; auto-expiry is future work.
- No rate limiting on `POST /api/v1/orders` yet, so one client can reserve a lot of stock with
  orders it never intends to complete.
- Customers cannot look up their own order yet (needs a customer token).
- The dashboard polls every 3 s rather than receiving pushes (WebSockets/SSE are an optional extra).
- The dashboard token lives in `sessionStorage`, which is acceptable for a demo but not for production auth.
- Single API token per merchant; no staff accounts yet (ADR-008).
- Load tests ran with the load generator on the same machine as the system, so absolute numbers are a lower bound (see the report's limitations).
