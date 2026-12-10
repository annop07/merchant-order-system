# ADR-009: Outbox worker design

**Status:** Accepted (week 4)

## Context
ADR-007 put every order event in `outbox_events` inside the business transaction. Now
something must deliver those rows to downstream systems (here: a mock customer-notification
service) reliably, while several worker instances may run at once and the downstream can be
slow, flaky or down.

## Decisions

### 1. Claim with `SELECT … FOR UPDATE SKIP LOCKED`, hold the lock while delivering
A batch is claimed and its outcomes are written in **one transaction**. Rows locked by one
worker are skipped by the others, so two workers never deliver the same event at the same time.

| Option | For | Against |
|---|---|---|
| **Lock held during delivery (chosen)** | Simple; a crash rolls back the claim automatically: no lease bookkeeping | Transaction stays open while the downstream call runs; bounded by `PUBLISH_TIMEOUT` × batch size |
| Lease columns (`locked_by`, `locked_until`), commit, deliver, commit again | Short transactions | Must handle expired leases, clock assumptions, more states |
| `LISTEN/NOTIFY` push | Lower latency | Notifications are lost while no listener is connected; still needs polling as a fallback |

The downstream call here is fast and has a timeout, so a held lock is acceptable. If delivery
became slow (seconds) or batches large, switch to leases.

### 2. Per-order ordering
An event is only eligible when no **earlier** event of the same `aggregate_id` is still
pending (`NOT EXISTS` on `outbox_events_aggregate_idx`). A locked-but-uncommitted earlier event
also counts as pending, so a second worker cannot overtake the first. Customers therefore never
get "ready" before "accepted".

Cost: one order's events go through one per batch, so a burst of transitions on the same order is
serialized. Different orders still go in parallel.

### 3. Retries: exponential backoff with equal jitter, then dead-letter
`delay = d/2 + rand·d/2`, where `d = base · 2^(attempt−1)` capped at `max` (defaults 1 s → 5 min).
Jitter stops events that failed together during an outage from all retrying at the same instant
and knocking the recovering service over again. After `MAX_ATTEMPTS` (default 8 attempts: 7 waits of
d = 1, 2, 4 … 64 s with jitter, so 64–127 s in total) the event gets `failed_at`: **dead-lettered, never silently dropped**. Errors wrapped with
`outbox.ErrPermanent` are dead-lettered immediately.

Policy choice: a dead letter **unblocks** later events of the same order (otherwise one poison
event would freeze that order's notifications forever). Operators can re-queue it from the
dashboard (`POST /api/v1/outbox/events/{id}/retry`).

Consequence: a re-queued event can reach the consumer **after** newer events of the same order,
so per-order ordering is guaranteed only while no dead letter is re-queued. The consumer
therefore also checks staleness: an event older than one it already delivered for that order is
recorded as `superseded` and not sent (a cancelled order's customer never gets "we received your
order" afterwards).

### 4. At-least-once, with an idempotent consumer
An event is marked published only after the consumer acknowledged it, in the claim transaction.
If the worker dies after the consumer stored the event but before commit, the event is delivered
again. The consumer (`internal/notify`) keys its side effect on the event ID
(`notification_logs.event_id` primary key) and only counts repeats.

### 5. Shutdown
SIGTERM lets the batch in hand finish, then exits. SIGKILL or a crash is also safe: it is exactly
the rollback case above.

## Consequences
- Verified by tests in `backend/tests/outbox_test.go` (crash after delivery, hard stop mid-backlog,
  four concurrent workers, dead-letter + re-queue) and by killing the real container (see test plan).
- Mutation checks: removing `FOR UPDATE SKIP LOCKED` produced ~390 duplicate deliveries in the
  concurrent-workers test; removing the ordering `NOT EXISTS` produced ~20 out-of-order deliveries.
  Both are caught every run.
- Polling adds up to `POLL_INTERVAL` (500 ms) of latency when the outbox was idle.
