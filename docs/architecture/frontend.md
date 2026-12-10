# Merchant Dashboard: Frontend Design

## Stack and why

| Choice | Reason |
|---|---|
| React 19 + TypeScript (strict) + Vite | Required stack; strict mode catches API-shape mistakes at compile time |
| TanStack Query | Server state (caching, polling, retries, invalidation after mutations) without hand-written `useEffect` fetch code |
| React Router | Four pages plus login |
| Tailwind CSS v4 | Theme tokens live in one `@theme` block in `src/index.css` |
| Fontsource packages | Fonts are bundled, so there are no requests to a font CDN |
| Vitest | Unit tests for the parts with real logic (money parsing, timers, error mapping) |

No component library: the UI is small and the "kitchen ticket" look is custom.

## Data flow

```
page component ─▶ hook (src/api/hooks.ts) ─▶ api client (src/api/client.ts) ─▶ fetch /api/v1/... ─▶ Vite proxy ─▶ Go API
```

- **The API is the source of truth.** The board renders buttons from each order's
  `allowed_actions`; the frontend never decides whether a transition is legal.
- **Polling:** board columns refresh every 3 s (one query per status). Mutations invalidate
  `['orders']` and `['products']`, so the board, stats and stock update immediately after an action.
- **Errors:** `parseResponse` maps the API envelope `{"error": {code, message, details, request_id}}`
  to an `ApiError`; mutations show it as a toast including the code and request ID, which matches
  the backend log line for that request. 4xx errors are never retried (the answer won't change);
  network errors are retried twice.
- **Money:** amounts stay integer satang end to end. User input like `65.50` is parsed with string
  arithmetic (`parseBahtToSatang`), never `parseFloat(x) * 100`.
- **One origin, no CORS:** in development Vite proxies `/api` and `/health` to `localhost:8080`;
  in Docker, nginx (`frontend/nginx.conf.template`) does the same for the production build and adds
  security headers and caching. See [deployment.md](../deployment.md).

## Auth

The login screen calls `GET /api/v1/merchant` with the token; on success the token is kept in
`sessionStorage` and sent as a bearer token. It is cleared on 401 or "Disconnect".
This matches ADR-008's v1 scope; real staff logins would replace it.

## Visual design

- Theme: "the pass", a dark warm-steel counter with orders as cream thermal-paper tickets
  (CSS mask for the torn edge), a brushed-metal rail per column, faint film grain.
- Type: Bricolage Grotesque (display), Instrument Sans (UI), JetBrains Mono (ticket numbers,
  prices, timers), IBM Plex Sans Thai as fallback so Thai names and notes render properly.
- Status colours: chili (new) → mustard (accepted) → ember (cooking) → basil (ready).
- Motion: tickets "print" in with a staggered clip-path animation; all motion is disabled under
  `prefers-reduced-motion`.
- Responsive: 4 columns ≥1280 px, 2 columns ≥768 px, 1 column on phones; the nav wraps to its own row.

## Simulator drills: what they do and don't prove

The rush-hour and duplicate-storm buttons fire parallel requests from the browser. Browsers
cap parallel connections per host, so requests are partly serialized: it's a **live demo**, not
proof. The proof is `backend/tests/concurrency_test.go` (100 truly simultaneous transactions)
and, in week 5, k6.
