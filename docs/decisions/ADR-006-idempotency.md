# ADR-006: Idempotency keys stored on the order row

**Status:** Accepted

## Context
Mobile clients retry when a response is lost. Without protection a retry creates a second order
and reserves stock twice.

## Options
1. Separate `idempotency_keys` table storing the full HTTP response (generic, works for any endpoint).
2. **Key + request hash on the `orders` row**, unique per merchant.

## Decision
Option 2, since only order creation needs it today:
- `Idempotency-Key` header is **required** on `POST /orders`.
- The order row is inserted **first** with `ON CONFLICT (merchant_id, idempotency_key) DO NOTHING`.
  A concurrent duplicate blocks on the unique index until the first transaction ends:
  - first commits → duplicate gets 0 rows, rolls back, reads the stored order, compares hashes;
  - first rolls back (e.g. out of stock) → duplicate proceeds as a fresh attempt.
- Same key, same payload → `200` + `Idempotent-Replayed: true` + the order's **current** state.
- Same key, different payload → `422 IDEMPOTENCY_KEY_REUSED`.
- The hash is SHA-256 of a canonical form (lines merged and sorted), so item order does not matter.

## Consequences
- No double reservation even for truly simultaneous duplicates (tested with 10 concurrent requests).
- Failed attempts are not cached. That is intended: nothing was created, so a retry should re-check stock.
- Keys are kept forever with the order. If key storage ever needs expiry, option 1 with a TTL is the upgrade path.
- Replays return current state rather than the byte-identical original response. That's fine for
  this client, but it's a deliberate deviation from strict response caching.
