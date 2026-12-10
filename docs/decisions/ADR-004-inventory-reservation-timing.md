# ADR-004: Reserve stock at order creation, consume it when preparation starts

**Status:** Accepted

## Context
The roadmap asks: reserve when the customer submits, or when the merchant accepts?
And when may an order still be cancelled?

## Options
1. **Reserve on accept.** Customers can place orders for stock that is already gone, and the
   merchant has to reject them, which is a bad experience and a lot of manual work at peak.
2. **Reserve on create.** Customer gets an immediate, truthful "sold out". Abandoned/rejected
   orders hold stock briefly until rejected or cancelled.
3. **Deduct on-hand immediately on create.** Simpler, but loses the difference between
   "promised" and "physically used", so cancellations need a restock that can double-count.

## Decision
Option 2, with a two-step stock model:
- `CREATED`: `reserved_qty += q` (only if `on_hand − reserved >= q`)
- reject / cancel (from `CREATED` or `ACCEPTED`): `reserved_qty -= q`
- start-preparation: `on_hand_qty -= q` and `reserved_qty -= q` (ingredients used)
- Cancel is **not** allowed from `PREPARING` onward.

## Consequences
- Overselling is prevented at the moment the customer orders.
- "Release exactly once" follows from the state machine: release only happens on a transition
  out of `CREATED`/`ACCEPTED`, and such a transition can only happen once (row lock + status check).
- Future work: auto-expire `CREATED` orders the merchant never answers (a scheduled job that
  cancels them), otherwise their reservations hold stock indefinitely.
