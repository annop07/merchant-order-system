#!/usr/bin/env bash
# Runs the k6 load tests in Docker against the running Compose stack, samples
# container CPU/memory while they run, then checks correctness in PostgreSQL:
#   * inventory ledger balances for every product the test used
#   * every order k6 saw created exists exactly once
#   * every outbox event of those orders was delivered (and how long it took)
#
# Usage (stack must be up: `make up`):
#   loadtest/run.sh all                    # the full benchmark set used in the report
#   loadtest/run.sh mixed 25               # mixed workload, 25 customer VUs
#   loadtest/run.sh rate 50 [products] [stock]
#   loadtest/run.sh hot 100                # all orders on one product with 2000 in stock
#   loadtest/run.sh step                   # 200..2000 RPS steps to find the breaking point (DURATION=30s)
# Env: DURATION (default 60s), RUN (results folder name)
set -euo pipefail
cd "$(dirname "$0")/.."

RUN="${RUN:-$(date +%Y%m%d-%H%M%S)}"
OUT="loadtest/results/$RUN"
DURATION="${DURATION:-60s}"
mkdir -p "$OUT"

sql() { docker compose exec -T postgres psql -U orders -d orders -tA -F ' | ' -c "$1"; }

sample_stats() { # file — sample container CPU/memory every 5 s until killed
  while true; do
    docker stats --no-stream --format '{{.Name}} cpu={{.CPUPerc}} mem={{.MemUsage}}' 2>/dev/null |
      grep -E 'api|postgres|worker|k6' | sed "s/^/$(date +%H:%M:%S) /" >>"$1"
    sleep 5
  done
}

k6run() { # label script [k6 -e args...]
  local label=$1 script=$2
  shift 2
  echo
  echo "=================== $label ($DURATION) ==================="
  sample_stats "$OUT/$label.docker-stats.txt" &
  local sampler=$!
  set +e
  docker compose --profile loadtest run --rm -e RUN="$RUN" -e LABEL="$label" -e DURATION="$DURATION" "$@" \
    k6 run --summary-export="/results/$RUN/$label.json" "/scripts/$script" 2>&1 | tee "$OUT/$label.txt"
  local code=${PIPESTATUS[0]}
  set -e
  kill "$sampler" 2>/dev/null || true
  echo "k6 exit code: $code (0 = all thresholds met, 99 = a threshold was missed, other = script error)" | tee -a "$OUT/$label.txt"
  verify "$label"
}

verify() { # label
  local label=$1 prefix="LT-$RUN-$1-%"
  local products="SELECT id FROM products WHERE sku LIKE '$prefix'"
  local orders="SELECT DISTINCT order_id FROM order_items WHERE product_id IN ($products)"

  # Give the outbox worker up to 60 s to deliver the run's events.
  for _ in $(seq 1 60); do
    [ "$(sql "SELECT count(*) FROM outbox_events WHERE aggregate_id IN ($orders) AND published_at IS NULL AND failed_at IS NULL")" = "0" ] && break
    sleep 1
  done

  {
    echo "--- correctness checks: $label"
    echo "inventory ledger (products | balanced | negative or oversold):"
    sql "WITH p AS ($products),
         stock_in AS (SELECT product_id, sum(delta) AS qty FROM inventory_adjustments WHERE product_id IN (SELECT id FROM p) GROUP BY 1),
         used AS (SELECT i.product_id,
                         COALESCE(sum(i.quantity) FILTER (WHERE o.status IN ('CREATED','ACCEPTED')), 0) AS open_qty,
                         COALESCE(sum(i.quantity) FILTER (WHERE o.status IN ('PREPARING','READY','COMPLETED')), 0) AS used_qty
                    FROM order_items i JOIN orders o ON o.id = i.order_id
                   WHERE i.product_id IN (SELECT id FROM p) GROUP BY 1)
         SELECT count(*),
                count(*) FILTER (WHERE pr.reserved_qty = COALESCE(u.open_qty, 0)
                                   AND pr.on_hand_qty = s.qty - COALESCE(u.used_qty, 0)),
                count(*) FILTER (WHERE pr.reserved_qty > pr.on_hand_qty OR pr.on_hand_qty < 0)
           FROM products pr JOIN stock_in s ON s.product_id = pr.id LEFT JOIN used u ON u.product_id = pr.id"
    echo "orders in DB by status:"
    sql "SELECT status, count(*) FROM orders WHERE id IN ($orders) GROUP BY 1 ORDER BY 1"
    local db_orders k6_orders
    db_orders=$(sql "SELECT count(*) FROM ($orders) x")
    k6_orders=$(node -e "const m=require('./$OUT/$label.json').metrics; console.log((m.orders_created||{}).count||0)")
    echo "orders k6 saw created: $k6_orders · orders in DB: $db_orders · $([ "$k6_orders" = "$db_orders" ] && echo MATCH || echo MISMATCH)"
    echo "outbox events (pending | published | dead) and delivery lag ms (p50 | p95 | p99 | max):"
    sql "SELECT count(*) FILTER (WHERE published_at IS NULL AND failed_at IS NULL),
                count(*) FILTER (WHERE published_at IS NOT NULL),
                count(*) FILTER (WHERE failed_at IS NOT NULL)
           FROM outbox_events WHERE aggregate_id IN ($orders)"
    sql "SELECT round(percentile_cont(0.5)  WITHIN GROUP (ORDER BY ms)::numeric, 1),
                round(percentile_cont(0.95) WITHIN GROUP (ORDER BY ms)::numeric, 1),
                round(percentile_cont(0.99) WITHIN GROUP (ORDER BY ms)::numeric, 1),
                round(max(ms)::numeric, 1)
           FROM (SELECT extract(epoch FROM published_at - occurred_at) * 1000 AS ms
                   FROM outbox_events WHERE aggregate_id IN ($orders) AND published_at IS NOT NULL) x"
  } | tee "$OUT/$label.verify.txt"
}

record_env() {
  {
    echo "run: $RUN"
    echo "date: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "host: $(sysctl -n machdep.cpu.brand_string 2>/dev/null || uname -m), $(sysctl -n hw.ncpu 2>/dev/null) cores, $(($(sysctl -n hw.memsize 2>/dev/null || echo 0) / 1073741824)) GB RAM"
    echo "docker: $(docker info --format '{{.NCPU}} CPUs, {{.MemTotal}} bytes for the Docker VM')"
    echo "git: $(git rev-parse --short HEAD)$(git diff --quiet || echo ' (+ uncommitted changes)')"
    echo "db rows before: $(sql "SELECT (SELECT count(*) FROM orders) || ' orders, ' || (SELECT count(*) FROM outbox_events) || ' outbox events'")"
  } >"$OUT/environment.txt"
}

record_env
case "${1:-all}" in
  mixed) k6run "mixed${2:-10}" mixed.js -e CUSTOMERS="${2:-10}" ;;
  rate) k6run "rate${2:-50}-p${3:-20}" rate.js -e RATE="${2:-50}" -e PRODUCTS="${3:-20}" -e STOCK="${4:-100000}" ;;
  hot) k6run "hot${2:-100}" rate.js -e RATE="${2:-100}" -e PRODUCTS=1 -e STOCK=2000 ;;
  all)
    for c in 10 25 50; do k6run "mixed$c" mixed.js -e CUSTOMERS="$c"; done
    for r in 50 100; do k6run "rate$r-p20" rate.js -e RATE="$r" -e PRODUCTS=20 -e STOCK=100000; done
    k6run "hot100" rate.js -e RATE=100 -e PRODUCTS=1 -e STOCK=2000
    ;;
  step) # increasing constant rates to find where latency or errors break down
    for r in ${STEPS:-200 400 800 1200 1600 2000}; do
      k6run "step$r" rate.js -e RATE="$r" -e PRODUCTS=50 -e STOCK=100000
    done
    ;;
  *) echo "unknown scenario: $1" >&2; exit 2 ;;
esac
echo
echo "results: $OUT  (summary table: node loadtest/report.mjs $OUT)"
