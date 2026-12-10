-- 0001_init: core schema for the Merchant Order Reliability System.
--
-- Design notes (see docs/architecture/database.md for the full ERD):
--   * Money is stored as integer satang (1 THB = 100 satang) to avoid floating point errors.
--   * Inventory invariants are enforced by CHECK constraints as a last line of defence;
--     the application also enforces them with conditional UPDATEs.
--   * Every state change writes an outbox event in the same transaction (transactional outbox).

CREATE TABLE merchants (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name           TEXT        NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
    -- SHA-256 of the merchant API token. The raw token is never stored.
    api_token_hash BYTEA       NOT NULL UNIQUE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE products (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    merchant_id  UUID        NOT NULL REFERENCES merchants (id),
    sku          TEXT        NOT NULL CHECK (length(sku) BETWEEN 1 AND 64),
    name         TEXT        NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
    price_satang BIGINT      NOT NULL CHECK (price_satang >= 0),
    -- Physical stock the merchant has.
    on_hand_qty  INTEGER     NOT NULL DEFAULT 0 CHECK (on_hand_qty >= 0),
    -- Stock promised to open orders but not yet consumed.
    reserved_qty INTEGER     NOT NULL DEFAULT 0 CHECK (reserved_qty >= 0),
    is_active    BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT products_reserved_within_on_hand CHECK (reserved_qty <= on_hand_qty),
    CONSTRAINT products_merchant_sku_key UNIQUE (merchant_id, sku)
);

CREATE INDEX products_merchant_name_idx ON products (merchant_id, name);

-- Audit trail of manual stock changes (restocks, wastage, corrections).
CREATE TABLE inventory_adjustments (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    product_id    UUID        NOT NULL REFERENCES products (id),
    delta         INTEGER     NOT NULL CHECK (delta <> 0),
    reason        TEXT        NOT NULL CHECK (length(reason) BETWEEN 1 AND 200),
    on_hand_after INTEGER     NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX inventory_adjustments_product_idx ON inventory_adjustments (product_id, created_at DESC);

CREATE TABLE orders (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    merchant_id     UUID        NOT NULL REFERENCES merchants (id),
    -- Human-friendly number shown on the dashboard. Gaps are expected
    -- (rolled-back and duplicate inserts still consume sequence values).
    order_number    BIGINT GENERATED ALWAYS AS IDENTITY UNIQUE,
    idempotency_key TEXT        NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 255),
    -- SHA-256 of the normalized request body, used to detect key reuse with a different payload.
    request_hash    BYTEA       NOT NULL,
    status          TEXT        NOT NULL CHECK (status IN
        ('CREATED', 'ACCEPTED', 'PREPARING', 'READY', 'COMPLETED', 'REJECTED', 'CANCELLED')),
    customer_name   TEXT        NOT NULL CHECK (length(customer_name) BETWEEN 1 AND 100),
    note            TEXT        NOT NULL DEFAULT '' CHECK (length(note) <= 500),
    subtotal_satang BIGINT      NOT NULL DEFAULT 0 CHECK (subtotal_satang >= 0),
    -- Why the order was rejected or cancelled.
    status_reason   TEXT        NOT NULL DEFAULT '' CHECK (length(status_reason) <= 500),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at    TIMESTAMPTZ,
    CONSTRAINT orders_merchant_idempotency_key UNIQUE (merchant_id, idempotency_key)
);

-- Order history: newest first, optionally filtered by status, keyset-paginated on (created_at, id).
CREATE INDEX orders_merchant_created_idx ON orders (merchant_id, created_at DESC, id DESC);
CREATE INDEX orders_merchant_status_created_idx ON orders (merchant_id, status, created_at DESC, id DESC);

CREATE TABLE order_items (
    id                    BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    order_id              UUID    NOT NULL REFERENCES orders (id) ON DELETE CASCADE,
    product_id            UUID    NOT NULL REFERENCES products (id),
    -- Snapshots keep historical orders correct after a product is renamed or repriced.
    product_name_snapshot TEXT    NOT NULL,
    unit_price_satang     BIGINT  NOT NULL CHECK (unit_price_satang >= 0),
    quantity              INTEGER NOT NULL CHECK (quantity > 0),
    line_total_satang     BIGINT  NOT NULL,
    CONSTRAINT order_items_line_total_matches CHECK (line_total_satang = unit_price_satang * quantity),
    CONSTRAINT order_items_order_product_key UNIQUE (order_id, product_id)
);

CREATE TABLE outbox_events (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Monotonic sequence: now() is the transaction start time, so several events
    -- in one transaction share occurred_at. sequence_no gives a stable order.
    sequence_no     BIGINT GENERATED ALWAYS AS IDENTITY UNIQUE,
    aggregate_type  TEXT        NOT NULL,
    aggregate_id    UUID        NOT NULL,
    event_type      TEXT        NOT NULL,
    payload         JSONB       NOT NULL,
    occurred_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Delivery bookkeeping, used by the background worker (week 4).
    published_at    TIMESTAMPTZ,
    attempts        INTEGER     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_error      TEXT,
    -- Set when retries are exhausted (dead-lettered); such events are reported, never silently dropped.
    failed_at       TIMESTAMPTZ
);

-- The worker only ever scans undelivered events that are due, so a partial index keeps it small.
CREATE INDEX outbox_events_pending_idx ON outbox_events (next_attempt_at, sequence_no)
    WHERE published_at IS NULL AND failed_at IS NULL;
CREATE INDEX outbox_events_aggregate_idx ON outbox_events (aggregate_id, sequence_no);
