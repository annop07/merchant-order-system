# ADR-005: Conditional UPDATEs for stock, row lock for order transitions

**Status:** Accepted

## Context
Two customers may try to buy the last unit at the same time; two staff members may press
"cancel" on the same order at the same time.

## Options
| Approach | How | Trade-off |
|---|---|---|
| A. Atomic conditional UPDATE | `UPDATE products SET reserved = reserved + q WHERE id = $1 AND on_hand - reserved >= q` and check rows affected | One round trip, lock held only for the statement's row; can't run arbitrary Go logic between read and write |
| B. `SELECT ... FOR UPDATE` then UPDATE | Lock row, read, decide in Go, write | Flexible; two round trips; lock held longer |
| C. SERIALIZABLE isolation | Let Postgres detect conflicts | Must retry on serialization failures; harder to reason about under load |

## Decision
- **Stock:** approach A. Under READ COMMITTED, a concurrent UPDATE of the same row waits for
  the first transaction, then re-evaluates its `WHERE` against the committed row, so the
  second buyer sees the reduced availability. CHECK constraints back this up.
- **Order transitions:** approach B on the order row. The decision ("is this transition legal?")
  lives in Go (the state machine), so the row must be locked while deciding.
- **Deadlocks:** multi-product orders touch product rows in ascending product-ID order
  (`inventory.Normalize`). Lock order is always order row → product rows.

## Consequences
- Verified by `TestConcurrentOrders_NeverOversell`, `TestCancel_ConcurrentCancelsReleaseStockOnce`,
  `TestConcurrentMultiItemOrders_NoDeadlock`.
- Hot products serialize on their row. That is correct behaviour; week 5 load tests will show the cost.
