# ADR-008: Merchant API tokens for authentication (v1)

**Status:** Accepted, to be revisited in week 3

## Context
Merchant endpoints must be protected, and every query must be scoped to the caller's merchant.
A full login system (users, passwords, sessions/JWT, refresh) is real work and not the focus of
this project.

## Decision
- Each merchant has one long random API token, sent as `Authorization: Bearer <token>`.
- Only `sha256(token)` is stored. A fast hash is acceptable because tokens are high-entropy
  random strings, not human passwords (those would need bcrypt/argon2).
- Middleware resolves the token to a `merchant_id` and puts it in the request context; services
  always filter by it, so one merchant can never read or change another's data (returns 404, not 403,
  to avoid revealing that the resource exists).
- `POST /orders` is public (customer-facing) and takes `merchant_id` in the body.

## Consequences
- Simple and testable; handlers only depend on `auth.MerchantID(ctx)`.
- No per-user audit trail, no token rotation UI. When the dashboard needs staff logins, replace the
  middleware with user accounts + short-lived JWTs. Handlers and services do not change.
- Customer-side order lookup (order tracking) is not exposed yet. It would need a customer token.
