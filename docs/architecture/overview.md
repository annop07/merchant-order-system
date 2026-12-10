# Architecture Overview

## High-level view

A **modular monolith** ([ADR-001](../decisions/ADR-001-modular-monolith.md)): one Go
process with clear internal modules, one PostgreSQL database. The outbox worker (week 4)
starts inside the same codebase as a separate `cmd/worker` entry point.

```mermaid
flowchart TD
    C[Customer client<br/>simulated] -->|POST /orders + Idempotency-Key| API
    D[Merchant dashboard<br/>React, week 3] -->|Bearer token| API

    subgraph API[Go REST API - cmd/api]
        MW[Middleware<br/>request ID · logging · recover · auth]
        O[orders<br/>state machine · idempotency]
        P[products]
        I[inventory<br/>reserve · release · consume · adjust]
        E[events<br/>outbox writer]
        MW --> O & P
        O --> I
        P --> I
        O --> E
    end

    API --> PG[(PostgreSQL)]
    W[Outbox worker<br/>cmd/worker, week 4] -->|poll pending events| PG
    W --> N[Notification sink<br/>mock]
```

## Modules and dependencies

| Package | Responsibility | Depends on |
|---|---|---|
| `internal/orders` | Create orders, idempotency, state machine, transitions, history, stats | inventory, events |
| `internal/products` | Product catalogue CRUD, stock-adjustment use case | inventory |
| `internal/inventory` | The **only** code that changes `on_hand_qty` / `reserved_qty` | — |
| `internal/events` | Append events to the outbox inside the caller's transaction | — |
| `internal/auth` | Bearer-token middleware, puts merchant ID in the context | — |
| `internal/platform/*` | Config, DB pool/tx/migrations, error type, JSON helpers | — |
| `internal/server` | Wires routes and middleware (shared by `cmd/api` and API tests) | all |

Dependencies only point "down" (orders → inventory, never inventory → orders), so
`inventory` and `events` can be tested and reasoned about alone.

Inside a module the layers are: **handler** (HTTP decode/encode only) → **service**
(validation, transaction boundary, business rules) → **SQL** (pgx queries taking a
`database.DBTX`, which is either the pool or a transaction).

## Request flow: create order

```mermaid
sequenceDiagram
    participant C as Client
    participant H as orders.Handler
    participant S as orders.Service
    participant DB as PostgreSQL

    C->>H: POST /orders (Idempotency-Key: k)
    H->>S: Create(input)
    S->>S: validate, merge + sort lines, hash payload
    S->>DB: BEGIN
    S->>DB: INSERT order ... ON CONFLICT (merchant_id, key) DO NOTHING
    alt key already used
        DB-->>S: 0 rows (waited for the other tx if it was in flight)
        S->>DB: ROLLBACK
        S->>DB: SELECT order by key, compare hash
        S-->>H: existing order (replayed) or 422
    else new key
        loop each product, ascending ID
            S->>DB: UPDATE products SET reserved += q WHERE available >= q
            alt 0 rows
                S->>DB: ROLLBACK
                S-->>H: 409 INSUFFICIENT_INVENTORY
            end
        end
        S->>DB: INSERT order_items (one statement, unnest)
        S->>DB: UPDATE orders SET subtotal
        S->>DB: INSERT outbox_events (order.created)
        S->>DB: COMMIT
        S-->>H: new order
    end
    H-->>C: 201 / 200 / 409 / 422
```

## Request flow: state transition (e.g. cancel)

1. `BEGIN`
2. `SELECT status FROM orders WHERE id = $1 AND merchant_id = $2 FOR UPDATE` (serializes actions on one order)
3. `orders.Next(status, action)` (pure state-machine lookup; invalid → 409, rollback)
4. Apply the stock effect (release or consume) for the order's lines, in product-ID order
5. `UPDATE orders SET status = ...`
6. `INSERT outbox_events (...)`
7. `COMMIT`

Lock order is always **order row → product rows (ascending ID)**, and order creation
locks only product rows (ascending ID), so there is no lock cycle and no deadlock.

## Error contract

Every error response looks like:

```json
{ "error": { "code": "INSUFFICIENT_INVENTORY", "message": "Not enough inventory available.",
             "details": { "product_id": "…", "requested": "2", "available": "1" },
             "request_id": "9f2c…" } }
```

Services return `apperr.Error{Kind, Code}`; one function in `httpx` maps `Kind` to the
HTTP status. Unknown errors are logged with the request ID and returned as a generic 500.
