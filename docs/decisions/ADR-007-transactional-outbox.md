# ADR-007: Transactional outbox for order events

**Status:** Accepted. Write side in week 2, worker in week 4 (details: [ADR-009](ADR-009-outbox-worker.md))

## Context
Other parts of the platform (customer notifications, rider dispatch, analytics) need to know when
an order changes. Publishing directly after `COMMIT` can lose the event if the process crashes in
between; publishing before `COMMIT` can announce a change that is then rolled back.

## Decision
- Each state change inserts a row into `outbox_events` **in the same transaction** as the change
  (`events.Append(ctx, tx, ...)`). Both commit or neither does.
- A worker (`cmd/worker`) polls due rows with `SELECT ... FOR UPDATE SKIP LOCKED` (so several worker
  instances never take the same row), delivers them, and sets `published_at`. On failure it increments `attempts`,
  stores `last_error` and sets `next_attempt_at = now() + backoff(attempts)` (exponential with
  jitter). After N attempts it sets `failed_at` (dead letter) so the event is visible, not lost.
- Delivery is **at-least-once**. Consumers must de-duplicate using the event `id`
  (the mock notification sink keeps a processed-ID table, `notification_logs`, to prove this).

## Consequences
- No lost events after commit: tested by killing the worker mid-batch, in Go tests and with `docker compose kill -s SIGKILL`.
- Small extra write per transition.
- Event order per order is preserved via `sequence_no`.
