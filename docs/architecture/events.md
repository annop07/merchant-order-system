# Events and the Outbox Worker

Design rationale: [ADR-007](../decisions/ADR-007-transactional-outbox.md) (why an outbox) and
[ADR-009](../decisions/ADR-009-outbox-worker.md) (how the worker delivers).

## Flow

```mermaid
sequenceDiagram
    participant API as Go API
    participant DB as PostgreSQL
    participant W as Outbox worker
    participant N as Notification service (mock)

    API->>DB: BEGIN · UPDATE orders · INSERT outbox_events · COMMIT
    loop every batch
        W->>DB: BEGIN · SELECT due events FOR UPDATE SKIP LOCKED
        W->>N: Publish(event)
        N->>DB: INSERT notification_logs ON CONFLICT (event_id) → count duplicate
        alt delivered
            W->>DB: SET published_at
        else failed
            W->>DB: attempts+1, last_error, next_attempt_at = now + backoff
        else failed MAX_ATTEMPTS times / permanent error
            W->>DB: SET failed_at (dead letter)
        end
        W->>DB: COMMIT
    end
```

## Event catalogue

| `event_type` | Emitted when | Payload |
|---|---|---|
| `order.created` | Customer places an order (stock reserved) | `order_id, order_number, merchant_id, status, subtotal_satang, items[]` |
| `order.accepted` | CREATED → ACCEPTED | `order_id, merchant_id, from_status, to_status, reason` |
| `order.rejected` | CREATED → REJECTED (stock released) | same, `reason` set if given |
| `order.preparation_started` | ACCEPTED → PREPARING (stock consumed) | same |
| `order.ready` | PREPARING → READY | same |
| `order.completed` | READY → COMPLETED | same |
| `order.cancelled` | CREATED/ACCEPTED → CANCELLED (stock released) | same, `reason` set if given |

Every event also has an `id` (UUID, the de-duplication key for consumers), a global
`sequence_no`, `aggregate_type = "order"` and `aggregate_id = order id`.

## Event lifecycle

```mermaid
stateDiagram-v2
    [*] --> pending: committed with the order change
    pending --> published: delivered
    pending --> retrying: delivery failed
    retrying --> published: delivered on a later attempt
    retrying --> dead_lettered: MAX_ATTEMPTS reached
    pending --> dead_lettered: permanent error
    dead_lettered --> pending: operator re-queues
    published --> [*]
```

| State | Columns |
|---|---|
| pending | `published_at IS NULL AND failed_at IS NULL AND attempts = 0` |
| retrying | same, `attempts > 0`, `next_attempt_at` in the future, `last_error` set |
| published | `published_at` set |
| dead_lettered | `failed_at` set |

## Guarantees

| Guarantee | Mechanism |
|---|---|
| No event lost after the order change commits | Same transaction (outbox) |
| No event lost if the worker crashes | Claim + outcome in one transaction; crash → rollback → event due again |
| No two workers deliver the same event at once | `FOR UPDATE SKIP LOCKED` |
| Events of one order arrive in order (except a re-queued dead letter) | Claim requires no earlier pending event for the same `aggregate_id`; a dead letter unblocks later events |
| A re-queued old event never overrides newer news | Consumer marks events older than one it already delivered as `superseded` and does not send them |
| Duplicate deliveries have no duplicate effect | Consumer keys its side effect on the event ID |
| Repeatedly failing events are visible, not dropped | Dead letter (`failed_at`), dashboard + re-queue |

**Not guaranteed:** exactly-once delivery (impossible across two systems without a shared
transaction); global ordering across different orders.

## Configuration (`cmd/worker`)

| Variable | Default | Meaning |
|---|---|---|
| `WORKER_BATCH_SIZE` | 50 | Events per claim transaction |
| `WORKER_POLL_INTERVAL` | 500ms | Wait after an empty batch |
| `WORKER_MAX_ATTEMPTS` | 8 | Dead-letter after this many failures (≈64–127 s of retrying with the default backoff) |
| `WORKER_BACKOFF_BASE` / `WORKER_BACKOFF_MAX` | 1s / 5m | Exponential backoff range |
| `WORKER_PUBLISH_TIMEOUT` | 5s | Per-event delivery timeout |
| `SINK_FAILURE_RATE` | 0 | **Demo only:** share of deliveries the mock service fails |
| `SINK_DELAY` | 0s | **Demo only:** artificial latency per delivery |

## Operating it

```bash
make up                  # API + worker + Postgres
make flaky               # restart the worker against a notification service that fails 30% of calls
make worker-normal       # back to a healthy notification service
make kill-worker         # SIGKILL the worker (events wait in the outbox, nothing is lost)
make up                  # start it again; the backlog drains
docker compose up -d --scale worker=3   # several workers; SKIP LOCKED shares the work
```

The dashboard's **Events** page shows the pipeline live: waiting/retrying/delivered/dead-letter
counts, delivery lag p50/p95, duplicates absorbed by the consumer, a warning when events
pile up (worker down), and a re-queue button for dead letters.
