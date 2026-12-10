#!/usr/bin/env node
// Turns k6 --summary-export JSON files from one run folder into Markdown tables.
// Usage: node loadtest/report.mjs loadtest/results/<run>
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'

const dir = process.argv[2]
if (!dir) {
  console.error('usage: node loadtest/report.mjs loadtest/results/<run>')
  process.exit(2)
}

const order = (name) => {
  const m = /^(mixed|rate|hot)(\d+)/.exec(name)
  return m ? ['mixed', 'rate', 'hot'].indexOf(m[1]) * 1000 + Number(m[2]) : 9999
}
const files = readdirSync(dir)
  .filter((f) => f.endsWith('.json'))
  .sort((a, b) => order(a) - order(b))

const v = (metric) => (metric ? (metric.values ?? metric) : undefined)
const ms = (x) => (x == null ? '–' : x < 10 ? x.toFixed(2) : x.toFixed(1))
const pct = (x) => (x == null ? '–' : `${(x * 100).toFixed(2)}%`)

const overview = []
const endpoints = []
for (const f of files) {
  const label = f.replace(/\.json$/, '')
  const m = JSON.parse(readFileSync(join(dir, f), 'utf8')).metrics
  const reqs = v(m.http_reqs)
  const failed = v(m.http_req_failed)
  overview.push(
    `| ${label} | ${reqs?.count ?? '–'} | ${reqs?.rate?.toFixed(1) ?? '–'} | ${pct(failed?.rate ?? failed?.value)} | ` +
      `${v(m.orders_created)?.count ?? 0} | ${v(m.orders_sold_out)?.count ?? 0} | ${v(m.orders_replayed)?.count ?? 0} | ` +
      `${v(m.dropped_iterations)?.count ?? 0} | ${pct(v(m.checks)?.rate ?? v(m.checks)?.value)} |`,
  )
  for (const [key, metric] of Object.entries(m)) {
    const match = /^http_req_duration\{(.+)\}$/.exec(key)
    if (!match || match[1] === 'expected_response:true') continue
    const t = v(metric)
    if (!t || t['p(95)'] == null) continue
    endpoints.push(
      `| ${label} | ${match[1].replace(/^name:/, '')} | ${ms(t.med)} | ${ms(t['p(95)'])} | ${ms(t['p(99)'])} | ${ms(t.max)} |`,
    )
  }
}

console.log('| Scenario | HTTP requests | req/s | Failed | Orders created | Sold out (409) | Replays | Dropped | Checks |')
console.log('|---|---:|---:|---:|---:|---:|---:|---:|---:|')
console.log(overview.join('\n'))
console.log()
console.log('| Scenario | Endpoint | p50 ms | p95 ms | p99 ms | max ms |')
console.log('|---|---|---:|---:|---:|---:|')
console.log(endpoints.join('\n'))
