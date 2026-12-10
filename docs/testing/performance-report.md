# Performance Report

All numbers below were **measured** on 2026-12-11 with k6. Raw k6 summaries, CPU samples and
correctness checks are in [`loadtest/results/bench-20261211-0240/`](../../loadtest/results/bench-20261211-0240)
and [`…-step/`](../../loadtest/results/bench-20261211-0240-step). Read the
[limitations](#limitations) before quoting any of them.

## Summary

| Question | Answer (measured) |
|---|---|
| Does it meet the project target (p95 at 50–100 RPS)? | Yes. `POST /orders` p95 **5.5 ms at 50 orders/s** and **3.6 ms at 100 orders/s**, 0 errors |
| Is it still correct under load? | Yes, in every run: 0 oversold units, inventory ledger balanced for every product, every order k6 saw created exists exactly once in the DB, every outbox event delivered |
| Hot product (all orders on 1 item, 2,000 in stock, 100 orders/s) | **Exactly 2,000** orders created, 4,001 cleanly rejected as sold out, p95 3.4 ms |
| Highest clean step | **1,600 new orders/s** (1,762 req/s incl. retries), p95 3.4 ms, p99 11.6 ms, 0 errors |
| First bottleneck | The **outbox worker** (a single instance), not the API: event lag grows from <0.5 s to ~26 s p95 at 1,600 orders/s. Events are delayed, never lost |
| Where does CPU go? | Postgres (≈225% of one core at 2,000 orders/s), then the API (≈67%) |

## Environment and method

| | |
|---|---|
| Machine | Apple M2 (4 performance + 4 efficiency cores), 16 GB RAM, macOS 26.6 |
| Docker | Docker Desktop VM with 8 CPUs, 7.75 GB; Postgres 17, API, worker and k6 all in containers on **the same machine** |
| Code | API/worker images built from commit `a8d9f2c` (week 4). The later review fixes only touch input validation |
| Load generator | k6 2.4.0 in a container on the Compose network (`http://api:8080`), so Docker Desktop port forwarding is not measured |
| Data | 727 orders in the DB before the main run; about 204k after the step test |
| Settings | API pool 20 connections, worker batch 50, poll interval 500 ms |

Scenarios (`loadtest/`):

- **mixed** (closed model, 60 s): N customers each place an order about every second (1–3 lines,
  5% retried with the same Idempotency-Key), 1 kitchen VU moves its own orders through the
  lifecycle, 5 dashboards poll the board every 3 s.
- **rate** (open model, 60 s): a fixed number of new orders per second regardless of latency, 10%
  retried with the same key. Spread over 20 products, or **hot**: 1 product with limited stock.
- **step** (30 s each): rate test at 200 → 2,000 new orders/s over 50 products.

After every run, `loadtest/run.sh` checks the database: inventory ledger per product
(`reserved = open order quantity`, `on_hand = stock in − consumed`), k6's created count vs DB
rows, and outbox delivery.

## Results

### Mixed workload (60 s each)

| Customers | HTTP req/s | Failed | Orders | `POST /orders` p50 / p95 / p99 ms | transitions p95 | board poll p95 | stats p95 |
|---:|---:|---:|---:|---|---:|---:|---:|
| 10 | 64 | 0% | 599 | 5.3 / 9.7 / 13.6 | 7.2 | 12.0 | 13.3 |
| 25 | 137 | 0% | 1,497 | 3.9 / 7.9 / 15.0 | 6.1 | 10.6 | 10.8 |
| 50 | 261 | 0% | 3,003 | 2.8 / 6.6 / 22.8 | 4.8 | 17.2 | 17.1 |

Idempotent retries (same key) answered in p95 2.2–2.8 ms, always with the original order.

### Fixed order rate (60 s each)

| Scenario | Orders/s | Created | Sold out | `POST /orders` p50 / p95 / p99 / max ms |
|---|---:|---:|---:|---|
| 20 products | 50 | 3,001 | 0 | 4.0 / 5.5 / 6.4 / 20 |
| 20 products | 100 | 6,001 | 0 | 2.1 / 3.6 / 4.7 / 178 |
| **hot: 1 product, 2,000 stock** | 100 | **2,000** | **4,001** | 2.2 / 3.4 / 5.2 / 158 |

### Step test (30 s per step, 50 products)

| New orders/s | HTTP req/s | Failed | `POST /orders` p50 / p95 / p99 ms | Event lag p50 / p95 | API CPU | Postgres CPU |
|---:|---:|---:|---|---|---:|---:|
| 200 | 220 | 0% | 1.6 / 2.3 / 4.8 | 0.26 s / 0.48 s | 13% | 21% |
| 400 | 443 | 0% | 1.0 / 1.3 / 2.1 | 0.25 s / 0.48 s | 16% | 33% |
| 800 | 880 | 0% | 0.9 / 1.2 / 2.8 | 0.25 s / 0.48 s | 26% | 42% |
| 1,200 | 1,319 | 0% | 0.8 / 1.5 / 5.2 | 0.15 s / 0.47 s | 38% | 99% |
| 1,600 | 1,762 | 0% | 1.0 / 3.4 / 11.6 | **16 s / 26 s** | 55% | 143% |
| 2,000 | 2,190 | 0% | 1.3 / 6.8 / 39.9 | **26 s / 51 s** | 67% | 225% |

CPU is a percentage of one core (Docker's convention), averaged over the run. At 2,000/s k6 could not
start 124 of ~60,000 iterations on time (`dropped_iterations` threshold missed): the load generator
was sharing the CPU, so this step is **not** a clean measurement.

## Findings

**1. The API has large headroom over the target.** The brief asked for p95 at 50–100 RPS. The
order endpoint stayed under 7 ms p95 up to 2,000 orders/s, and under 3.5 ms up to 1,600. The
conditional-UPDATE design keeps row locks for microseconds, so even the hot product (every order
on the same row) was no slower than the spread case at 100 orders/s.

**2. The first real bottleneck is the single outbox worker.** Up to 1,200 orders/s event lag stays
under 0.5 s; at 1,600/s it jumps to 16–26 s, while the worker uses only about 7% of a core. It is
latency-bound, not CPU-bound: each event costs sequential round trips (deliver, then `UPDATE`
the row), roughly 0.6 ms each, which caps one worker near 1,500 events/s. Every event was still
delivered (0 pending, 0 dead letters after each run): the outbox absorbed the burst as designed.
Candidate fixes for the optimization day, to be measured: batch the `published_at` updates into
one statement, deliver a batch concurrently, or run several workers (`--scale worker=3` already
works safely thanks to `SKIP LOCKED`).

**3. Event lag has a floor equal to the poll interval.** With a 500 ms poll, lag is p50 ≈ 250 ms /
p95 ≈ 480 ms at any load below the worker's limit. Experiment (rate 50/s, 30 s,
[`…-exp-poll50ms`](../../loadtest/results/bench-20261211-0240-exp-poll50ms)): with a 50 ms poll, lag fell to **p50 27.5 ms / p95 52.9 ms**. The cost is 20
polling queries per second per idle worker instead of 2. `LISTEN/NOTIFY` would give low lag
without the polling cost.

**4. Postgres is where the CPU goes.** At 2,000 orders/s, Postgres used about 2.25 cores and the
API about 0.7. Scaling the API horizontally would not help much before the database does;
the next steps are query-level (fewer statements per order, e.g. combining the order insert and
subtotal update) and connection-pool tuning.

**5. Dashboard reads are the slowest endpoints.** In the mixed test, board polls and stats were
the highest p95 (about 17 ms at 50 customers), and `GET /orders/stats` counts every order of the
merchant on each poll. The step test leaves about 204k orders in the database, a realistic dataset for
the planned `EXPLAIN ANALYZE` / index comparison (after a database reset, regenerate it with
`DURATION=30s loadtest/run.sh step`).

**6. Unexplained, noted honestly:**
- Latency at the lowest loads (mixed10, step200) was higher than at moderate loads. This is likely
  warm-up and CPU frequency scaling on idle cores, but not verified.
- Isolated maxima of 150–185 ms appear in several runs while p99 stays low. Possible causes are
  Go GC or Docker VM scheduling. Not investigated.

## Limitations

- **One laptop.** The load generator, API, worker and database compete for the same CPUs.
  Absolute numbers would differ on separate machines; treat them as a lower bound for this code and
  a relative comparison between scenarios.
- **Short runs** (30–60 s) on a small dataset at the start; no soak test for leaks or GC drift.
- **No network latency** between services; real deployments add milliseconds per round trip, which
  would hurt the worker most (finding 2).
- **The step test spreads load over 50 products.** A hot product at very high rates was not tested.

## Reproduce

```bash
make up
make loadtest                      # mixed 10/25/50, rate 50/100, hot 100 (≈8 min)
DURATION=30s loadtest/run.sh step  # 200…2000 orders/s
node loadtest/report.mjs loadtest/results/<run>
```

## Resume-ready statements (backed by the numbers above)

- "Load-tested with k6: `POST /orders` p95 **3.6 ms at 100 orders/s** and **3.4 ms at 1,600 orders/s**
  with 0 errors on a single laptop, while post-run database checks confirmed 0 oversold units and
  every order and event accounted for."
- "Under a hot-product test (6,000 attempts on 2,000 units at 100 orders/s), exactly 2,000 orders
  succeeded and 4,001 were rejected as sold out."
- "Found through load testing that the single outbox worker, not the API, was the first
  bottleneck (event lag 0.5 s → 26 s p95 above ~1,500 events/s), and showed experimentally that a
  shorter poll interval cuts event lag from ~480 ms to ~53 ms p95, at the cost of more idle polling."
