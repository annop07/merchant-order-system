# Test Plan and Results

Only results that were actually run are recorded here. Load-test numbers (p50/p95/p99)
will be added in week 5. None are claimed before then.

## How to run

```bash
make test-unit          # no Docker needed
make test-integration   # starts postgres:17-alpine with Testcontainers
```

Both suites run with Go's race detector (`-race`).

## Coverage of the critical scenarios (roadmap §8.2)

| # | Scenario | Test | Expected | Result (2026-12-11) |
|---|---|---|---|---|
| 1 | 100 concurrent 1-unit orders, stock 20 | `TestConcurrentOrders_NeverOversell` | exactly 20 succeed, 80 × `INSUFFICIENT_INVENTORY`, reserved = 20, 20 `order.created` events | Pass |
| 2 | Same request ×10 at once, one Idempotency-Key | `TestIdempotency_ConcurrentDuplicatesCreateOneOrder` | 1 order, 1 fresh + 9 replays, stock reserved once, 1 event | Pass |
| 3 | Complete an order still in `CREATED` | `TestInvalidTransition_LeavesOrderUnchanged` | 409, status and `updated_at` unchanged, no extra event | Pass |
| 4 | Cancel releases stock; repeated cancel does not | `TestCancelAndReject_ReleaseReservation`, `TestCancel_ConcurrentCancelsReleaseStockOnce` (10 concurrent cancels) | 1 success, stock released exactly once | Pass |
| 5 | Worker restart mid-processing | `TestWorker_HardStopMidBacklog_NoEventLost` + real `SIGKILL` of the container (below) | every committed event delivered, no duplicate effect | Pass |

## Additional correctness tests

| Test | What it proves |
|---|---|
| `TestConcurrentMultiItemOrders_NoDeadlock` | 60 concurrent orders listing products A,B in opposite order all succeed (lock ordering works) |
| `TestConcurrentAdjustmentsAndOrders_KeepInvariant` | Orders racing with stock write-offs never break `0 <= reserved <= on_hand` |
| `TestCreateOrder_PartialFailureRollsBackEverything` | If one line is out of stock, no order, items, events or reservations remain (atomicity) |
| `TestFullLifecycle_ConsumesStockAndEmitsEvents` | Stock consumed at start-preparation; five events in the right order |
| `TestCannotCancelOncePreparing` | Business rule from ADR-004 |
| `TestIdempotency_SameKeyDifferentPayloadIsRejected` | 422, no extra reservation |
| `TestIdempotency_FailedAttemptCanBeRetried` | Failed attempts are not cached |
| `TestOrderItemsKeepPriceSnapshot` | Renaming/repricing a product does not change past orders |
| `TestInactiveProductCannotBeOrdered`, `TestStockAdjustment_CannotGoBelowReserved` | Inventory rules |
| `TestAPI_OrderFlowAndErrorContract` | HTTP status codes, error envelope, auth, strict JSON, replay header |
| `TestAPI_OrderHistoryPagination` | Cursor pagination returns every order exactly once; stats endpoint |
| `orders/statemachine_test.go` | Every allowed transition **and** every disallowed status × action pair |
| `orders/validation_test.go` | Input validation, Thai text length counted in characters, request-hash canonicalization |

## Do the tests actually catch bugs? (mutation check)

A passing concurrency test only means something if it fails when the protection is removed.
The `FOR UPDATE` was deleted from the order-row lock in `orders.Service.Transition` and
`TestCancel_ConcurrentCancelsReleaseStockOnce` was run 30 times:

- The test **failed in most runs**: several goroutines read `CREATED` at the same time and all
  tried to release stock.
- Stock was still never corrupted, because the second line of defence (the release UPDATE's
  `WHERE reserved_qty >= q` plus the CHECK constraint) rejected the extra releases. Those requests
  surfaced as 500 errors instead of a clean 409.
- One run passed: concurrency bugs are probabilistic, which is why the test starts all goroutines
  behind a barrier and why it is worth running with `-count=N` in CI.

The lock was restored afterwards.

## Frontend (week 3)

| Check | How | Result (2026-12-11) |
|---|---|---|
| Unit tests | Vitest: baht→satang parsing (incl. float traps like `1.15`), timers, ticket numbers, API error mapping | 21 pass |
| Types / lint | `tsc -b` (strict), oxlint | Clean |
| Manual E2E in a browser against the real API | Login; accept and reject (with reason, verified stored via API); stock write-off refused with `STOCK_BELOW_RESERVED` toast; place order + "retry same request" → 201 then 200 replayed with the same order number | Pass |
| Live drills from the simulator | Rush hour: 30 orders vs 11 in stock → 11 created, 19 `INSUFFICIENT_INVENTORY`. Duplicate storm: 1 created, 9 replayed | Pass |
| Responsive | 375 px (no horizontal overflow), 800 px, 1400 px | Pass |

No automated browser (Playwright) tests yet: candidate for week 5.

## Outbox worker (week 4)

| Test | What it proves | Result |
|---|---|---|
| `outbox/backoff_test.go` | Exponential growth, cap, jitter bounds, no overflow | Pass |
| `TestWorker_DeliversEveryEventExactlyOnce` | 30 events → 30 notifications, 0 duplicates | Pass |
| `TestWorker_RetriesWithBackoffThenSucceeds` | Failed events get a future `next_attempt_at` and are **not** retried early; succeed after 2 failures | Pass |
| `TestWorker_DeadLettersAndKeepsPerOrderOrdering` | While `order.created` is failing, `order.accepted` waits; after 3 attempts it is dead-lettered, the next event flows; re-queue works and is refused for non-dead events | Pass |
| `TestWorker_PermanentErrorIsDeadLetteredImmediately` | `ErrPermanent` skips retries | Pass |
| `TestWorker_CrashAfterDeliveryBeforeCommit_…` | Consumer got the event, worker died before commit → redelivered; consumer shows 1 notification, 1 duplicate absorbed | Pass |
| `TestWorker_HardStopMidBacklog_NoEventLost` | 120 events, worker killed after ≥30 → a new worker delivers all 120, one notification each | Pass |
| `TestWorker_ConcurrentWorkers_NoDoubleDeliveryAndOrderPreserved` | 4 workers, 200 events (5 per order) → 0 duplicates, 0 out-of-order arrivals per order | Pass |
| `TestAPI_OutboxAdmin` | Stats/list/retry endpoints, validation, 404 | Pass |

### Mutation checks (worker)

| Mutation | Test that caught it | Runs caught |
|---|---|---|
| Removed `FOR UPDATE SKIP LOCKED` from the claim | ConcurrentWorkers: 388–395 duplicate deliveries | 3/3 |
| Removed the per-order `NOT EXISTS` | ConcurrentWorkers: 19–22 out-of-order events; DeadLetters: later event delivered first | 3/3 each |

Source restored and verified byte-identical afterwards.

### Real process kill (Docker, 2026-12-11)

1. Stopped the worker, placed **300** orders through the API (all 201) → 300 pending events.
2. Started the worker with `SINK_DELAY=15ms`, sent **SIGKILL** after 2.5 s.
3. At the kill: **100/300** marked published; **38** events had already reached the consumer but
   were not marked published (the in-flight batch was rolled back).
4. Restarted the worker: **300/300** published, **300** distinct notifications,
   **38 duplicate deliveries absorbed**, 0 events with more than one notification.

### Failure injection (Docker)

Worker with `SINK_FAILURE_RATE=0.5`, `WORKER_MAX_ATTEMPTS=3`, `WORKER_BACKOFF_BASE=400ms`, seed
script run: retries visible in logs with jittered delays (~200–260 ms for the first retry),
5 events dead-lettered, then re-queued one from the dashboard's Events page.

## Independent code review and fixes (week 5)

A separate reviewer read the code for defects, without running it and without the author's reasoning to
anchor on. It found no high-severity defect. Each finding was checked against the code, then fixed
with a regression test:

| Finding | Fix | Regression test |
|---|---|---|
| UUIDs only lower-cased, not canonicalized: `{uuid}` / no-hyphen / `urn:uuid:` spellings bypassed line merging and the per-product limit, broke the request hash, and could **deadlock** (lock order came from raw strings) | `validate.UUID` returns the canonical form everywhere (orders, products, outbox admin) | `TestConcurrentOrders_MixedUUIDSpellings_NoDeadlock`, `TestValidateCreate_CanonicalizesUUIDSpellings`, `…SplitSpellingsCannotBypassQuantityLimit`. **Mutation check:** with the old code Postgres reported `deadlock detected` in 3/3 runs (only 6–28 of 60 orders succeeded) |
| NUL bytes / invalid UTF-8 passed validation, then Postgres returned an error → 500 | `validate.Text` rejects them → 400 | `TestValidateCreate_RejectsUnstorableText`, API test |
| Product name, SKU and adjustment reason limits counted **bytes**: Thai names were capped near 66 characters | Count characters (`validate.Len`) | API test: 150-character Thai name → 201 |
| Board loaded the **newest** 100 orders per column, so the longest-waiting ones disappeared | `GET /orders?sort=oldest`; board uses it and takes totals from `/orders/stats`, with "+N not shown" | API pagination test (oldest-first ascending across pages) |
| Re-queued dead letter could reach the customer after newer events ("received" after "cancelled"); docs over-claimed ordering | Consumer marks events older than one already delivered as `superseded` and does not send them; docs qualified (migration 0003) | Dead-letter test: re-queued `order.created` is superseded |
| ADR-009 said retries last "≈4 minutes"; the defaults give 64–127 s | Corrected | – |

Not fixed here, left as a deliberate exercise: public order endpoint has no rate limit,
`CREATED` orders never expire (stock can be tied up), and `INSUFFICIENT_INVENTORY` exposes the
exact available count to anonymous callers.

## Load testing (week 5)

See [performance-report.md](performance-report.md). Every k6 run is followed by SQL checks in
`loadtest/run.sh`; across 13 runs (up to ~60,000 orders in 30 s) all showed 0 oversold units, a
balanced ledger, k6's created count equal to DB rows, and every outbox event delivered.

## Still to do

- `EXPLAIN ANALYZE` of order history and stats on the ~200k-order dataset (created by
  `DURATION=30s loadtest/run.sh step`), with and without indexes.
- Outbox worker throughput improvements, measured against the step test.
- Automated browser tests (Playwright).
