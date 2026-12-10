# ADR-007: Transactional outbox for order events

**Status:** Accepted (write side done; worker in week 4)

## Context
Other parts of the platform (customer notifications, rider dispatch, analytics) need to know when
an order changes. Publishing directly after `COMMIT` can lose the event if the process crashes in
between; publishing before `COMMIT` can announce a change that is then rolled back.

## Decision
- Each state change inserts a row into `outbox_events` **in the same transaction** as the change
  (`events.Append(ctx, tx, ...)`). Both commit or neither does.
- A worker (week 4) polls due rows with `SELECT ... FOR UPDATE SKIP LOCKED` (so several worker
  instances never take the same row), delivers them, and sets `published_at`. On failure it increments `attempts`,
  stores `last_error` and sets `next_attempt_at = now() + backoff(attempts)` (exponential with
  jitter). After N attempts it sets `failed_at` (dead letter) so the event is visible, not lost.
- Delivery is **at-least-once**. Consumers must de-duplicate using the event `id`
  (the mock notification sink will keep a processed-ID table to prove this).

## Consequences
- No lost events after commit (tested in week 4 by killing the worker mid-batch).
- Small extra write per transition.
- Event order per order is preserved via `sequence_no`.
