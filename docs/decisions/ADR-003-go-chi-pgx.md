# ADR-003: Go + chi + pgx with handwritten SQL

**Status:** Accepted

## Context
The correctness of this system depends on *exact* SQL: conditional UPDATEs, `ON CONFLICT`,
`FOR UPDATE`, and statement order inside a transaction. The data-access layer must not hide that.

## Options
| Choice | Considered | Why chosen / not |
|---|---|---|
| Router | **chi**, Gin, net/http | chi uses standard `http.Handler`s, so middleware and `httptest` work with no adapter; Gin's binding/validation is convenient but we want explicit validation and strict JSON decoding anyway |
| DB access | **pgx + handwritten SQL**, sqlc, GORM | GORM hides the queries we most need to control. sqlc is a good next step (type-safe generated code from the same SQL) but adds a codegen step; with ~25 queries, handwritten pgx is still readable |
| Migrations | **small embedded runner**, golang-migrate, goose | ~70 lines, forward-only, advisory-locked; easy to swap for goose later |

## Decision
Go 1.26, chi v5, pgx v5 (pool), SQL written in the service files next to the logic that
depends on it. Every query function accepts `database.DBTX` so it runs inside the caller's transaction.

## Consequences
- Reviewers can read every SQL statement that affects stock.
- No compile-time check of SQL against the schema, so integration tests against real Postgres
  are mandatory (and exist). Moving to sqlc stays on the table.
