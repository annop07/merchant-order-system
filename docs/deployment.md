# Deployment

Everything runs from one `docker-compose.yml`: no local Go, Node or Postgres needed.

## Services

| Service | Image | Port (local) | Role |
|---|---|---|---|
| `web` | `frontend/Dockerfile`: React build served by nginx 1.29 | **8088** | Merchant dashboard; proxies `/api` and `/health` to `api` (one origin, no CORS) |
| `api` | `backend/Dockerfile`: distroless, static Go binary | 8080 | REST API; runs DB migrations at startup (advisory-locked) |
| `worker` | same image as `api`, entrypoint `/worker` | – | Outbox worker; safe to run several (`--scale worker=3`) |
| `postgres` | `postgres:17-alpine` | 5432 | Database (volume `pgdata`) |
| `k6` | `grafana/k6:2.4.0` | – | Load tests only (profile `loadtest`, not started by `up`) |

## Run locally

```bash
make up          # builds and starts postgres, api, worker, web
make seed        # optional demo menu and orders
```

Open **http://localhost:8088** and log in with the development token `dev-merchant-token`.
(In production builds the login page does not show this hint.)

| Command | What it does |
|---|---|
| `make logs` / `make worker-logs` | Follow API / worker logs (JSON) |
| `make down` | Stop everything; data stays in the `pgdata` volume |
| `docker compose down -v` | Stop and **delete all data** |
| `make dashboard` | Vite dev server with hot reload on :5173 (for frontend work; uses the API on :8080) |
| `WEB_PORT=9000 make up` | Use another port if 8088 is taken |

## Configuration

| Variable | Used by | Default (dev) | Notes |
|---|---|---|---|
| `POSTGRES_PASSWORD` | postgres, api, worker | `orders-dev-password` | Required in production |
| `DEV_MERCHANT_TOKEN` | api | `dev-merchant-token` | Creates/updates the merchant with this API token at startup. v1 has no merchant admin API, so this is also how production gets its merchant: use a long random value (`openssl rand -hex 32`) |
| `WEB_PORT` | web | 8088 (prod override: 80) | Host port of the dashboard |
| `API_UPSTREAM` | web | `http://api:8080` | Where nginx proxies `/api` |
| `WORKER_POLL_INTERVAL` | worker | 500ms | Lower = less event lag, more idle queries ([report](testing/performance-report.md)) |
| `WORKER_MAX_ATTEMPTS`, `WORKER_BACKOFF_BASE` | worker | 8, 1s | Retry policy ([events.md](architecture/events.md)) |
| `SINK_FAILURE_RATE`, `SINK_DELAY` | worker | 0, 0s | **Demo only**: failure injection; forced to 0 by the prod override |

Secrets go in a `.env` file next to `docker-compose.yml` (git-ignored); see `.env.example`.

## Production on a single server

`docker-compose.prod.yml` turns the dev setup into a production setup:
- Postgres and the API are no longer published on the host. Only nginx is reachable, on port 80.
- Startup fails if `POSTGRES_PASSWORD` or `DEV_MERCHANT_TOKEN` is missing.
- Failure injection is forced off.
- Containers restart automatically.

```bash
# on the server (any Linux VM with Docker; 2 vCPU / 2 GB is plenty for this load)
git clone <your repo> && cd <repo>
cat > .env <<EOF
POSTGRES_PASSWORD=$(openssl rand -hex 24)
DEV_MERCHANT_TOKEN=$(openssl rand -hex 32)
EOF
docker compose -f docker-compose.yml -f docker-compose.prod.yml up -d --build
```

Checklist before calling it production:

- [ ] **TLS.** nginx listens on plain HTTP. Put a TLS-terminating proxy in front (e.g. Caddy with
  automatic certificates, or the cloud provider's load balancer). The merchant token must never
  travel over plain HTTP.
- [ ] **Backups.** For example a nightly
  `docker compose exec -T postgres pg_dump -U orders orders | gzip > backup-$(date +%F).sql.gz`,
  copied off the server. Test a restore once.
- [ ] **Rate limiting** on `POST /api/v1/orders` (open task; see the known limitations in the README).
- [ ] **Monitoring.** `GET /health/live` (process up) and `/health/ready` (DB reachable) through nginx.
  Logs are JSON on stdout (`docker compose logs`); alert on outbox dead letters (Events page / `GET /api/v1/outbox/stats`).
- [ ] **Updates.** `git pull && docker compose -f docker-compose.yml -f docker-compose.prod.yml up -d --build`.
  Migrations run automatically and only once (advisory lock). `index.html` is served `no-cache`
  and assets are content-hashed, so browsers pick up a new frontend immediately.

Cost: the brief's budget (฿0–800) covers a small VM for the demo period. Check current pricing
and free-tier terms of the provider you choose before provisioning.

## How the pieces talk

```
browser ──HTTP──▶ web (nginx :80)
                    ├── /            static React build (SPA fallback to index.html)
                    └── /api, /health ──▶ api:8080 ──▶ postgres:5432 ◀── worker
```

nginx re-resolves `api` through Docker's DNS on every request, so restarting or recreating the API
container does not break the proxy.

## Security headers (set by nginx)

Defined once in `frontend/nginx-security-headers.conf`: `Content-Security-Policy` (only same-origin
scripts, styles and connections; `data:` allowed for images and inlined font subsets; no framing),
`X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`. Hashed assets:
`Cache-Control: public, max-age=31536000, immutable`. `server_tokens off` hides the nginx version.

## Client IP

The API takes the client IP from `X-Real-IP` / `X-Forwarded-For` (chi `RealIP`) and logs it as
`remote_ip`. That is only trustworthy because nginx **overwrites** those headers with the address it
saw, and in production the API port is not published, so nginx is the only way in. Keep both true
before keying anything (such as a rate limiter) on client IP. In local development the API is also
open on :8080, where a client can still send its own headers.

If a TLS proxy sits in front of nginx, `$remote_addr` becomes the proxy's address: enable the
`set_real_ip_from` lines described in `frontend/nginx.conf.template`, for that proxy only.
