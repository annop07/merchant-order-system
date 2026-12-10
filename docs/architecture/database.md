# Database Design

Schema source of truth: [`backend/migrations/0001_init.sql`](../../backend/migrations/0001_init.sql).
Migrations are embedded in the binary and applied at startup under a Postgres advisory lock.

## ERD

```mermaid
erDiagram
    MERCHANTS ||--o{ PRODUCTS : sells
    MERCHANTS ||--o{ ORDERS : receives
    PRODUCTS ||--o{ INVENTORY_ADJUSTMENTS : "audited by"
    PRODUCTS ||--o{ ORDER_ITEMS : "ordered as"
    ORDERS ||--|{ ORDER_ITEMS : contains
    ORDERS ||--o{ OUTBOX_EVENTS : "emits (aggregate_id)"

    MERCHANTS {
        uuid id PK
        text name
        bytea api_token_hash UK "sha256, raw token never stored"
    }
    PRODUCTS {
        uuid id PK
        uuid merchant_id FK
        text sku "UK with merchant_id"
        text name
        bigint price_satang
        int on_hand_qty "CHECK >= 0"
        int reserved_qty "CHECK >= 0 and <= on_hand_qty"
        bool is_active
    }
    INVENTORY_ADJUSTMENTS {
        bigint id PK
        uuid product_id FK
        int delta "CHECK <> 0"
        text reason
        int on_hand_after
    }
    ORDERS {
        uuid id PK
        uuid merchant_id FK
        bigint order_number UK
        text idempotency_key "UK with merchant_id"
        bytea request_hash
        text status "CHECK in 7 statuses"
        text customer_name
        bigint subtotal_satang
        text status_reason
        timestamptz completed_at
    }
    ORDER_ITEMS {
        bigint id PK
        uuid order_id FK
        uuid product_id FK
        text product_name_snapshot
        bigint unit_price_satang
        int quantity "CHECK > 0"
        bigint line_total_satang "CHECK = price * qty"
    }
    OUTBOX_EVENTS {
        uuid id PK "event ID, used by consumers to de-duplicate"
        bigint sequence_no UK
        text aggregate_type
        uuid aggregate_id
        text event_type
        jsonb payload
        timestamptz published_at
        int attempts
        timestamptz next_attempt_at
        text last_error
        timestamptz failed_at
    }
```

## Constraints and why they exist

| Constraint | Protects against |
|---|---|
| `products_reserved_within_on_hand` (`reserved_qty <= on_hand_qty`), `on_hand_qty >= 0`, `reserved_qty >= 0` | Overselling or negative stock even if application code has a bug. The app enforces the same rules with conditional UPDATEs; the CHECKs are the safety net. |
| `products_merchant_sku_key` UNIQUE (merchant_id, sku) | Two products with the same SKU in one store |
| `orders_merchant_idempotency_key` UNIQUE (merchant_id, idempotency_key) | Duplicate orders from retries; also the point where concurrent duplicates **wait** for each other |
| `order_items_order_product_key` UNIQUE (order_id, product_id) | The same product twice in one order (the app merges lines first) |
| `order_items_line_total_matches` | Inconsistent money arithmetic |
| `orders.status` CHECK | Unknown statuses written by mistake |

## Indexes

| Index | Query it serves |
|---|---|
| `orders_merchant_created_idx (merchant_id, created_at DESC, id DESC)` | Order history, newest first, keyset pagination |
| `orders_merchant_status_created_idx (merchant_id, status, created_at DESC, id DESC)` | History filtered by status (e.g. the "incoming" tab) |
| `outbox_events_pending_idx (next_attempt_at, sequence_no) WHERE published_at IS NULL AND failed_at IS NULL` | Worker polling. Partial index stays small because delivered events drop out of it. |
| `outbox_events_aggregate_idx (aggregate_id, sequence_no)` | "Show me the event history of this order" |
| `products_merchant_name_idx (merchant_id, name)` | Product list |
| `inventory_adjustments_product_idx (product_id, created_at DESC)` | Stock audit trail per product |

Week 5 plan: seed ~100k orders, capture `EXPLAIN (ANALYZE, BUFFERS)` for the history
query with and without `orders_merchant_status_created_idx`, and record both latencies in
`docs/testing/performance-report.md`. Indexes speed reads but cost write time and space,
so the measurement decides whether each one stays.

## Design choices

- **UUID primary keys** for orders and products: safe to expose in URLs (not guessable or
  countable) and can be generated anywhere. A separate `order_number` gives staff a short number.
- **Integer satang** for money (no floating-point rounding).
- **Snapshots** of product name and price in `order_items`, so history stays correct after edits.
- **`TEXT` + `CHECK` for status** rather than a Postgres `ENUM`: adding a status is a simple
  constraint change instead of an `ALTER TYPE`.
