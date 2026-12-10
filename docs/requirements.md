# Requirements and Business Rules

## 1. Problem

Restaurants on a food-delivery platform receive orders from many customers at once.
A poorly designed order system can:

- create **duplicate orders** when a client retries a request after a timeout,
- **oversell** the last units of a product when two customers order at the same moment,
- **restore stock twice** when an order is cancelled twice,
- let an order **skip or reverse lifecycle steps** (e.g. "completed" before it was accepted),
- **lose notifications** when the process crashes between saving data and publishing an event.

This project builds a merchant order-management backend whose main goal is to stay
**correct under concurrency and partial failure**, not to have the richest UI.

## 2. Users

| User | Needs |
|---|---|
| Merchant | Receive, accept, reject, prepare, complete and cancel orders; see history and basic stats |
| Merchant administrator | Manage products, prices and stock |
| Customer (simulated) | Place an order and get a clear answer (created / out of stock / invalid) |
| Developer | Trace a failing request (request ID, structured logs) and inspect events |

Version 1 supports **one merchant** in practice, but every table carries `merchant_id`
and every query is scoped by it, so multi-merchant support needs no schema change.

## 3. Scope

**In scope (weeks 1–2, this milestone):** product management, stock adjustments, order
creation with idempotency, the order state machine, atomic inventory reservation,
transactional outbox writes, order history with pagination, basic stats, health checks,
unit + integration + concurrency tests.

**Next milestones:** React merchant dashboard (week 3), outbox worker with retry and
dead-lettering (week 4), k6 load tests, index benchmarks, CI hardening, demo (week 5).

**Non-goals for v1:** payments, delivery/rider assignment, multiple stores per merchant,
customer accounts, Kafka, microservices.

## 4. Functional requirements

| ID | Requirement | Priority | Acceptance criteria | Status |
|---|---|---|---|---|
| FR-01 | Merchant can list products | High | `GET /products` returns only the caller's products with on-hand, reserved and available qty | Done |
| FR-02 | Merchant can create and update products | High | SKU unique per merchant (409 on duplicate); price ≥ 0; SKU immutable | Done |
| FR-03 | Customer can create an order | High | `POST /orders` returns 201 with items, price snapshot and subtotal | Done |
| FR-04 | Cannot order more than available | **Critical** | 100 concurrent 1-unit orders vs 20 units → exactly 20 succeed, 80 get 409 | Done, tested |
| FR-05 | Merchant can accept or reject | High | Only from `CREATED`; reject releases stock | Done |
| FR-06 | Merchant can update preparation status | High | start-preparation → mark-ready → complete, in order only | Done |
| FR-07 | Retries do not create duplicate orders | **Critical** | 10 concurrent requests with one `Idempotency-Key` → 1 order, stock reserved once | Done, tested |
| FR-08 | Cancel/reject restores stock exactly once | **Critical** | 10 concurrent cancels → 1 succeeds, stock released once | Done, tested |
| FR-09 | Order events are recorded | High | Every state change writes an outbox row in the same transaction | Done, tested |
| FR-10 | Failed background jobs can be retried | High | Worker retries with backoff, dead-letters after N attempts | Week 4 (schema ready) |
| FR-11 | Merchant can view order history | Medium | Newest first, filter by status, cursor pagination | Done, tested |
| FR-12 | Health checks | Medium | `/health/live` (process) and `/health/ready` (DB ping) | Done |

## 5. Non-functional requirements

| Category | Requirement | How it is met |
|---|---|---|
| Consistency | Stock never negative, reserved never above on-hand | Conditional UPDATEs **and** CHECK constraints |
| Reliability | No event lost after commit | Transactional outbox |
| Performance | p50/p95/p99 measured, not assumed | k6 in week 5; request latency already logged per request |
| Security | Validate all input; protect merchant endpoints | Strict JSON decoding, field validation, bearer token auth, tokens stored hashed |
| Maintainability | Business logic separate from HTTP | handlers → services → SQL; state machine is a pure function |
| Testability | Rules testable without HTTP or DB | State machine and validation unit tests; DB tests via Testcontainers |
| Observability | Every request traceable | Request ID in logs, error bodies and `X-Request-Id` header |

## 6. Business rules

These were decided **before** writing the code because they shape the state machine
and the inventory model. Rationale is in [ADR-004](decisions/ADR-004-inventory-reservation-timing.md).

### 6.1 Order lifecycle

```
CREATED ──accept──▶ ACCEPTED ──start-preparation──▶ PREPARING ──mark-ready──▶ READY ──complete──▶ COMPLETED
   │                    │
   ├──reject──▶ REJECTED │
   └──cancel──▶ CANCELLED ◀──cancel──┘
```

| From | Action | To | Stock effect |
|---|---|---|---|
| CREATED | accept | ACCEPTED | none |
| CREATED | reject | REJECTED | release reservation |
| CREATED | cancel | CANCELLED | release reservation |
| ACCEPTED | start-preparation | PREPARING | **consume** (on-hand −q, reserved −q) |
| ACCEPTED | cancel | CANCELLED | release reservation |
| PREPARING | mark-ready | READY | none |
| READY | complete | COMPLETED | none |

Everything else returns `409 INVALID_STATE_TRANSITION` and changes nothing.
`COMPLETED`, `REJECTED` and `CANCELLED` are terminal.

### 6.2 Inventory

- `available = on_hand_qty − reserved_qty`.
- Stock is **reserved when the customer places the order** (not when the merchant accepts),
  so a customer is never told "order placed" for food that is already promised to someone else.
- Stock is **consumed when preparation starts**, the moment ingredients are actually used.
- An order **cannot be cancelled once preparation has started**: the food is already being
  made, and there is no reservation left to release. (Handling refunds/waste is out of scope.)
- A manual stock adjustment may not reduce on-hand below what is reserved for open orders.

### 6.3 Idempotency

- `POST /orders` **requires** an `Idempotency-Key` header (1–255 chars), scoped per merchant.
- Same key + same payload → the original order is returned (`200`, `Idempotent-Replayed: true`).
- Same key + different payload → `422 IDEMPOTENCY_KEY_REUSED`.
- A request that failed (e.g. out of stock) stores nothing; retrying the same key is evaluated again.
- Payload comparison ignores item order and merges duplicate product lines.

### 6.4 Money

All amounts are integers in **satang** (1 THB = 100 satang), never floating point.
Order items store a snapshot of the product name and unit price.
