# ADR-002: PostgreSQL as the only datastore for v1 (Redis deferred)

**Status:** Accepted

## Context
The system needs transactions across several tables, row-level locking, unique constraints
for idempotency, and CHECK constraints as a safety net for stock.

## Options
PostgreSQL, MySQL (InnoDB). Redis was listed in the original brief for caching and rate limiting.

## Decision
PostgreSQL 17. It has all of the above plus `INSERT ... ON CONFLICT`, partial indexes (used for
the outbox), `gen_random_uuid()`, and `RETURNING`.

Redis is **not** added yet. There is no measured read hotspot to cache, and caching stock
quantities would create a second source of truth that can disagree with the database,
which is exactly the bug class this project is about. Redis gets reconsidered in week 5
for rate limiting `POST /orders` or caching the product catalogue, if k6 shows a need.

## Consequences
- SQL uses Postgres-specific features (`ON CONFLICT`, `unnest`, partial indexes, `FOR UPDATE`).
- One fewer moving part in Docker Compose and in failure testing.
