# ADR-001: Start as a modular monolith

**Status:** Accepted

## Context
One developer, five weeks. The hard problems in this project (transactions, concurrency,
idempotency, reliable events) live *inside* the database transaction boundary. Splitting
orders and inventory into separate services would turn one ACID transaction into a
distributed transaction (sagas, compensations) before the core logic even works.

## Options
| Option | For | Against |
|---|---|---|
| Single unstructured monolith | Fastest start | Boundaries erode; hard to extract later |
| **Modular monolith** | One deploy, one transaction, enforced package boundaries | Needs discipline about dependencies |
| Microservices | Independent scaling/deploys | Network failures, distributed transactions, much more infra |

## Decision
A modular monolith: `orders`, `products`, `inventory`, `events`, `auth` as Go packages with
one-way dependencies. The outbox worker gets its own entry point (`cmd/worker`) so it can
run as a separate process without a code split.

## Consequences
- Order + stock changes stay in one ACID transaction.
- `inventory` is the only package that touches stock columns, so it could become a service later.
- Scaling is "more API replicas + one Postgres" until measurements say otherwise.
