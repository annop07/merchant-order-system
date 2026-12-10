-- 0002_outbox_delivery: delivery bookkeeping for the outbox worker and the
-- mock notification service it delivers to.

-- When the worker last tried to deliver the event (success or failure).
ALTER TABLE outbox_events ADD COLUMN last_attempt_at TIMESTAMPTZ;

-- Dashboard event list: newest first.
CREATE INDEX outbox_events_occurred_idx ON outbox_events (occurred_at DESC, sequence_no DESC);

-- Owned by the (simulated) notification service, not by the order system.
-- It is the consumer's own de-duplication store: delivery is at-least-once,
-- so the same event can arrive twice (e.g. the worker crashed after delivering
-- but before marking the event as published). The primary key on event_id
-- makes the side effect happen once; repeats only bump duplicate_deliveries.
CREATE TABLE notification_logs (
    event_id             UUID PRIMARY KEY,
    event_sequence_no    BIGINT      NOT NULL,
    aggregate_id         UUID        NOT NULL,
    event_type           TEXT        NOT NULL,
    message              TEXT        NOT NULL,
    -- Arrival order at the consumer, used to verify per-order ordering.
    arrival_no           BIGINT GENERATED ALWAYS AS IDENTITY UNIQUE,
    first_delivered_at   TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    duplicate_deliveries INTEGER     NOT NULL DEFAULT 0 CHECK (duplicate_deliveries >= 0)
);

CREATE INDEX notification_logs_aggregate_idx ON notification_logs (aggregate_id, arrival_no);
