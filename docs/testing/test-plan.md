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
| 5 | Worker restart mid-processing | — | pending events eventually delivered | **Week 4** |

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

## Still to do

- Week 4: worker crash/restart test, duplicate-delivery test with an idempotent consumer.
- Week 5: k6 at 10/25/50 VUs and 50–100 RPS, recording p50/p95/p99 and error rate;
  `EXPLAIN ANALYZE` of order history with and without the status index.
