// Open-model order load: a fixed number of NEW orders per second, whatever the
// latency (unlike closed VU loops, slow responses do not reduce the offered load).
// 10% of orders are immediately retried with the same Idempotency-Key, so the
// HTTP request rate is about 1.1 x RATE.
//
//   k6 run -e RATE=50  -e PRODUCTS=20 -e STOCK=100000 rate.js    # spread load
//   k6 run -e RATE=100 -e PRODUCTS=1  -e STOCK=2000    rate.js   # hot product: contention + sell-out
import http from 'k6/http'
import { check } from 'k6'
import { Counter } from 'k6/metrics'

import { TREND_STATS, createProducts, getMerchantId, placeOrder } from './lib/api.js'

const RATE = Number(__ENV.RATE || 50)
const PRODUCTS = Number(__ENV.PRODUCTS || 20)
const STOCK = Number(__ENV.STOCK || 100_000)
const DURATION = __ENV.DURATION || '60s'
const LABEL = __ENV.LABEL || `rate${RATE}-p${PRODUCTS}`

const created = new Counter('orders_created')
const soldOut = new Counter('orders_sold_out')
const replayed = new Counter('orders_replayed')
const unexpected = new Counter('orders_unexpected')

// 409 INSUFFICIENT_INVENTORY is a correct answer when stock runs out.
http.setResponseCallback(http.expectedStatuses(200, 201, 409))

export const options = {
  scenarios: {
    orders: {
      executor: 'constant-arrival-rate',
      rate: RATE,
      timeUnit: '1s',
      duration: DURATION,
      // At a few ms per request, even 2000 RPS needs only tens of concurrent VUs.
      preAllocatedVUs: Math.min(Math.max(20, RATE), 200),
      maxVUs: Math.min(RATE * 4, 1000),
    },
  },
  summaryTrendStats: TREND_STATS,
  thresholds: {
    http_req_failed: ['rate<0.01'],
    'http_req_duration{name:POST /orders}': ['p(95)<250'],
    'http_req_duration{name:POST /orders (retry)}': ['p(95)<250'],
    'http_req_duration{name:POST /orders,status:201}': ['p(95)<250'],
    'http_req_duration{name:POST /orders,status:409}': ['p(95)<250'],
    dropped_iterations: ['count<1'], // k6 could not keep up with the target rate
    checks: ['rate>0.999'],
  },
}

export function setup() {
  return { merchantId: getMerchantId(), products: createProducts(PRODUCTS, STOCK, LABEL) }
}

export default function (data) {
  const key = crypto.randomUUID()
  const product = data.products[Math.floor(Math.random() * data.products.length)]
  const items = [{ product_id: product, quantity: 1 }]
  const res = placeOrder(data.merchantId, items, key)

  if (res.status === 201) created.add(1)
  else if (res.status === 409 && res.json('error.code') === 'INSUFFICIENT_INVENTORY') soldOut.add(1)
  else unexpected.add(1)
  check(res, { 'order: 201 created or 409 sold out': (r) => r.status === 201 || r.status === 409 })

  if (Math.random() < 0.1) {
    const retry = placeOrder(data.merchantId, items, key, 'POST /orders (retry)')
    // Same key, same body: a created order is replayed; a sold-out attempt stored
    // nothing, so the retry is evaluated again (and is sold out again).
    const good = check(retry, {
      'retry is idempotent': (r) =>
        res.status === 201
          ? r.status === 200 && r.json('data.id') === res.json('data.id')
          : r.status === 409 || r.status === 201,
    })
    if (good && retry.status === 200) replayed.add(1)
    if (retry.status === 201) created.add(1) // only possible if stock was restocked meanwhile
  }
}
