// Mixed restaurant workload (closed model):
//   customers  — CUSTOMERS virtual users, each places an order roughly every second
//                (5% of orders are immediately retried with the same Idempotency-Key)
//   kitchen    — 1 VU that keeps moving every open order to the next status
//   dashboards — 5 open merchant dashboards polling the board every 3 s
//
// Usage: k6 run -e CUSTOMERS=10 -e DURATION=60s mixed.js
import http from 'k6/http'
import { check, sleep } from 'k6'
import { Counter } from 'k6/metrics'

import { BASE, CUSTOMER, TREND_STATS, createProducts, getMerchantId, merchantHeaders, ok, placeOrder, randomItems, tag } from './lib/api.js'

const CUSTOMERS = Number(__ENV.CUSTOMERS || 10)
const DURATION = __ENV.DURATION || '60s'

const ordersCreated = new Counter('orders_created')
const ordersReplayed = new Counter('orders_replayed')
const transitionsDone = new Counter('transitions_done')

export const options = {
  scenarios: {
    customers: { executor: 'constant-vus', exec: 'customer', vus: CUSTOMERS, duration: DURATION },
    kitchen: { executor: 'constant-vus', exec: 'kitchen', vus: 1, duration: DURATION },
    dashboards: { executor: 'constant-vus', exec: 'dashboard', vus: 5, duration: DURATION },
  },
  summaryTrendStats: TREND_STATS,
  // Thresholds on each tagged endpoint make k6 export per-endpoint percentiles.
  // Targets are the project's goals, not guarantees (see docs/testing/performance-report.md).
  thresholds: {
    http_req_failed: ['rate<0.01'],
    'http_req_duration{name:POST /orders}': ['p(95)<250'],
    'http_req_duration{name:POST /orders (retry)}': ['p(95)<250'],
    'http_req_duration{name:POST /orders/:id/:action}': ['p(95)<250'],
    'http_req_duration{name:GET /orders?status}': ['p(95)<250'],
    'http_req_duration{name:GET /orders/stats}': ['p(95)<250'],
    checks: ['rate>0.99'],
  },
}

export function setup() {
  return { merchantId: getMerchantId(), products: createProducts(10, 100_000, __ENV.LABEL || `mixed${CUSTOMERS}`) }
}

export function customer(data) {
  const key = crypto.randomUUID()
  const items = randomItems(data.products)
  const res = placeOrder(data.merchantId, items, key)
  if (ok(res, 201, 'order created (201)')) ordersCreated.add(1)

  // A client that lost the response retries with the same key.
  if (Math.random() < 0.05) {
    const retry = placeOrder(data.merchantId, items, key, 'POST /orders (retry)')
    const same = check(retry, {
      'retry replayed (200, same order)': (r) =>
        r.status === 200 && r.headers['Idempotent-Replayed'] === 'true' && r.json('data.id') === res.json('data.id'),
    })
    if (same) ordersReplayed.add(1)
  }
  sleep(0.5 + Math.random()) // think time: ~1 order per second per customer
}

// Oldest work first, like a real kitchen: hand over ready food, then advance the rest.
const PIPELINE = [
  ['READY', 'complete'],
  ['PREPARING', 'mark-ready'],
  ['ACCEPTED', 'start-preparation'],
  ['CREATED', 'accept'],
]

export function kitchen() {
  for (const [status, action] of PIPELINE) {
    const list = http.get(`${BASE}/api/v1/orders?status=${status}&limit=50`, { headers: merchantHeaders, ...tag('GET /orders?status') })
    if (!ok(list, 200, 'list orders (200)')) continue
    const reqs = list.json('data').filter((o) => o.customer_name === CUSTOMER).map((o) => ({
      method: 'POST',
      url: `${BASE}/api/v1/orders/${o.id}/${action}`,
      params: { headers: merchantHeaders, ...tag('POST /orders/:id/:action') },
    }))
    if (reqs.length === 0) continue
    for (const r of http.batch(reqs)) {
      if (ok(r, 200, 'transition (200)')) transitionsDone.add(1)
    }
  }
  sleep(0.5)
}

export function dashboard() {
  const cols = ['CREATED', 'ACCEPTED', 'PREPARING', 'READY'].map((s) => ({
    method: 'GET',
    url: `${BASE}/api/v1/orders?status=${s}&limit=100`,
    params: { headers: merchantHeaders, ...tag('GET /orders?status') },
  }))
  cols.push({ method: 'GET', url: `${BASE}/api/v1/orders/stats`, params: { headers: merchantHeaders, ...tag('GET /orders/stats') } })
  for (const r of http.batch(cols)) ok(r, 200, 'dashboard poll (200)')
  sleep(3)
}
