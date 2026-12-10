// Shared helpers for the k6 scripts. Runs inside the k6 container on the
// Compose network, so BASE_URL defaults to the API service name.
import http from 'k6/http'
import { check, fail } from 'k6'

export const BASE = __ENV.BASE_URL || 'http://api:8080'
const TOKEN = __ENV.TOKEN || 'dev-merchant-token'
export const RUN = __ENV.RUN || `${Date.now()}`
// Orders placed by this run carry this customer name, so the simulated kitchen
// only touches its own orders and never other data in the database.
export const CUSTOMER = `k6 ${RUN} ${__ENV.LABEL || ''}`.trim().slice(0, 100)

export const json = { 'Content-Type': 'application/json' }
export const merchantHeaders = { ...json, Authorization: `Bearer ${TOKEN}` }

// Every request gets a `name` tag so latency can be reported per endpoint.
export const tag = (name) => ({ tags: { name } })

// Percentiles reported in the summary export.
export const TREND_STATS = ['avg', 'min', 'med', 'p(90)', 'p(95)', 'p(99)', 'max', 'count']

export function getMerchantId() {
  const r = http.get(`${BASE}/api/v1/merchant`, { headers: merchantHeaders, ...tag('setup') })
  if (r.status !== 200) fail(`cannot authenticate merchant: ${r.status} ${r.body}`)
  return r.json('data.id')
}

// Creates `count` products for this run. SKUs carry the run id so the
// post-run SQL check can find exactly this run's products.
export function createProducts(count, stock, scenario) {
  const ids = []
  for (let i = 0; i < count; i++) {
    const r = http.post(
      `${BASE}/api/v1/products`,
      JSON.stringify({
        sku: `LT-${RUN}-${scenario}-${i}`,
        name: `Load test ${scenario} #${i}`,
        price_satang: 5000 + i * 100,
        initial_stock: stock,
      }),
      { headers: merchantHeaders, ...tag('setup') },
    )
    if (r.status !== 201) fail(`create product: ${r.status} ${r.body}`)
    ids.push(r.json('data.id'))
  }
  return ids
}

export function placeOrder(merchantId, items, key, name = 'POST /orders') {
  const body = JSON.stringify({ merchant_id: merchantId, customer_name: CUSTOMER, items })
  return http.post(`${BASE}/api/v1/orders`, body, { headers: { ...json, 'Idempotency-Key': key }, ...tag(name) })
}

export function randomItems(productIds) {
  const n = 1 + Math.floor(Math.random() * 3) // 1-3 lines
  const picked = new Set()
  while (picked.size < Math.min(n, productIds.length)) {
    picked.add(productIds[Math.floor(Math.random() * productIds.length)])
  }
  return [...picked].map((id) => ({ product_id: id, quantity: 1 + Math.floor(Math.random() * 2) }))
}

export const ok = (res, status, label) => check(res, { [label]: (r) => r.status === status })
