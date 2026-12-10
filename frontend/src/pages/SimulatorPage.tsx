import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'

import { ApiError, api } from '../api/client'
import { keys, useProducts } from '../api/hooks'
import type { CreateOrderInput, Product } from '../api/types'
import { useMerchant } from '../auth/context'
import { PageHeader } from '../components/Layout'
import { EmptyState } from '../components/ui'
import { formatMoney, ticketNo } from '../lib/format'

const NAMES = ['สมชาย', 'Nok', 'ปิยะนุช', 'Beam', 'วิภาวดี', 'Tong', 'อรุณี', 'Mild', 'ธนากร', 'Ploy']
const randomName = () => NAMES[Math.floor(Math.random() * NAMES.length)]
const newKey = () => crypto.randomUUID()

interface LogEntry {
  id: number
  at: Date
  key: string
  status: number
  label: string
  detail: string
  tone: 'ok' | 'replay' | 'err'
}

let logSeq = 0

export function SimulatorPage() {
  const merchant = useMerchant()
  const products = useProducts(true)
  const qc = useQueryClient()
  const active = (products.data ?? []).filter((p) => p.is_active)

  const [cart, setCart] = useState<Record<string, number>>({})
  const [name, setName] = useState(randomName)
  const [note, setNote] = useState('')
  const [key, setKey] = useState(newKey)
  const [last, setLast] = useState<{ body: CreateOrderInput; key: string } | null>(null)
  const [log, setLog] = useState<LogEntry[]>([])
  const [busy, setBusy] = useState(false)

  const items = Object.entries(cart)
    .filter(([, q]) => q > 0)
    .map(([product_id, quantity]) => ({ product_id, quantity }))
  const total = items.reduce((sum, i) => sum + (active.find((p) => p.id === i.product_id)?.price_satang ?? 0) * i.quantity, 0)

  const refresh = () => Promise.all([qc.invalidateQueries({ queryKey: keys.orders }), qc.invalidateQueries({ queryKey: keys.products })])

  async function send(body: CreateOrderInput, idemKey: string) {
    setBusy(true)
    try {
      const r = await api.placeOrder(body, idemKey)
      setLog((l) => [
        {
          id: ++logSeq,
          at: new Date(),
          key: idemKey,
          status: r.status,
          label: r.replayed ? 'Replayed' : 'Created',
          detail: `${ticketNo(r.order.order_number)} · ${r.order.status}${r.replayed ? ' · no new order, no extra stock reserved' : ''}`,
          tone: r.replayed ? 'replay' : 'ok',
        },
        ...l.slice(0, 19),
      ])
    } catch (e) {
      const err = e instanceof ApiError ? e : new ApiError(0, 'ERROR', String(e))
      setLog((l) => [
        { id: ++logSeq, at: new Date(), key: idemKey, status: err.status, label: err.code, detail: err.message, tone: 'err' },
        ...l.slice(0, 19),
      ])
    } finally {
      setBusy(false)
      void refresh()
    }
  }

  function placeOrder() {
    const body: CreateOrderInput = { merchant_id: merchant.id, customer_name: name, note: note || undefined, items }
    setLast({ body, key })
    void send(body, key)
  }

  function startNewOrder() {
    setCart({})
    setNote('')
    setName(randomName())
    setKey(newKey())
    setLast(null)
  }

  return (
    <>
      <PageHeader eyebrow="Customer side · test tool" title="Order simulator" />
      <p className="-mt-3 mb-6 max-w-2xl text-sm text-steel-400">
        Plays the customer app: it calls the public <code className="font-mono text-steel-200">POST /api/v1/orders</code>{' '}
        with an <code className="font-mono text-steel-200">Idempotency-Key</code>. Orders you place appear on the board.
      </p>

      {products.isSuccess && active.length === 0 && (
        <EmptyState title="Nothing on sale">Add a product (or switch one on) in Products first.</EmptyState>
      )}

      {active.length > 0 && (
        <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
          {/* Customer order form */}
          <section className="panel p-5">
            <h2 className="font-display text-xl font-bold">1 · Build an order</h2>
            <ul className="mt-4 divide-y divide-steel-800">
              {active.map((p) => (
                <li key={p.id} className="flex items-center gap-3 py-2.5">
                  <div className="min-w-0 flex-1">
                    <p className="truncate font-medium">{p.name}</p>
                    <p className="font-mono text-[11px] text-steel-500">
                      {formatMoney(p.price_satang)} · {p.available_qty} available
                    </p>
                  </div>
                  <Stepper
                    value={cart[p.id] ?? 0}
                    onChange={(q) => setCart((c) => ({ ...c, [p.id]: q }))}
                    label={p.name}
                  />
                </li>
              ))}
            </ul>

            <div className="mt-4 grid gap-4 sm:grid-cols-2">
              <div>
                <label className="label" htmlFor="s-name">Customer</label>
                <input id="s-name" className="field" value={name} maxLength={100} onChange={(e) => setName(e.target.value)} />
              </div>
              <div>
                <label className="label" htmlFor="s-note">Note</label>
                <input id="s-note" className="field" value={note} maxLength={500} placeholder="ไม่เผ็ด / no chili" onChange={(e) => setNote(e.target.value)} />
              </div>
            </div>

            <div className="mt-4 rounded-lg border border-steel-800 bg-steel-950/60 px-3 py-2">
              <p className="label mb-0.5">Idempotency-Key</p>
              <p className="truncate font-mono text-xs text-mustard">{key}</p>
            </div>

            <div className="mt-5 flex flex-wrap items-center gap-2">
              <button className="btn-primary" disabled={busy || items.length === 0 || !name.trim()} onClick={placeOrder}>
                Place order · {formatMoney(total)}
              </button>
              <button
                className="btn-ghost"
                disabled={busy || !last}
                onClick={() => last && void send(last.body, last.key)}
                title="Send the exact same request again, as a client would after a timeout"
              >
                ↻ Retry same request
              </button>
              <button className="btn-ghost" disabled={busy} onClick={startNewOrder}>
                New order
              </button>
            </div>
            <p className="mt-3 text-xs text-steel-500">
              "Retry same request" re-sends the same body and key. The API returns the original order (200, replayed)
              instead of creating a second one. Change the cart and place again with the same key to see
              <span className="font-mono"> 422 IDEMPOTENCY_KEY_REUSED</span>.
            </p>
          </section>

          {/* Response log */}
          <section className="panel flex flex-col p-5">
            <h2 className="font-display text-xl font-bold">2 · What the API answered</h2>
            {log.length === 0 ? (
              <p className="mt-4 text-sm text-steel-500">Responses appear here.</p>
            ) : (
              <ol className="mt-4 space-y-2">
                {log.map((e) => (
                  <li key={e.id} className="animate-rise rounded-lg border border-steel-800 bg-steel-950/50 px-3 py-2">
                    <div className="flex items-center gap-2 font-mono text-xs">
                      <span
                        className={`rounded px-1.5 py-0.5 font-bold ${
                          e.tone === 'ok' ? 'bg-basil/20 text-basil' : e.tone === 'replay' ? 'bg-mustard/20 text-mustard' : 'bg-chili/20 text-chili'
                        }`}
                      >
                        {e.status || 'ERR'}
                      </span>
                      <span className="font-semibold text-steel-200">{e.label}</span>
                      <span className="ml-auto text-steel-600">{e.at.toLocaleTimeString('en-GB')}</span>
                    </div>
                    <p className="mt-1 text-sm text-steel-400">{e.detail}</p>
                    <p className="mt-0.5 truncate font-mono text-[10px] text-steel-600">key {e.key}</p>
                  </li>
                ))}
              </ol>
            )}
          </section>
        </div>
      )}

      {active.length > 0 && <Drills products={active} merchantId={merchant.id} onDone={refresh} />}
    </>
  )
}

function Stepper({ value, onChange, label }: { value: number; onChange: (v: number) => void; label: string }) {
  return (
    <div className="flex items-center rounded-lg border border-steel-700">
      <button className="px-2.5 py-1 text-steel-400 hover:text-steel-100 disabled:opacity-30" disabled={value === 0} onClick={() => onChange(value - 1)} aria-label={`Remove one ${label}`}>
        −
      </button>
      <span className="w-7 text-center font-mono text-sm tabular-nums">{value}</span>
      <button className="px-2.5 py-1 text-steel-400 hover:text-steel-100 disabled:opacity-30" disabled={value >= 100} onClick={() => onChange(value + 1)} aria-label={`Add one ${label}`}>
        +
      </button>
    </div>
  )
}

interface DrillResult {
  title: string
  expectation: string
  counts: Record<string, number>
  pass: boolean
  ms: number
}

/** Fires many requests at once to show the two critical guarantees live. */
function Drills({ products, merchantId, onDone }: { products: Product[]; merchantId: string; onDone: () => Promise<unknown> }) {
  const [productId, setProductId] = useState(products[0].id)
  const [customers, setCustomers] = useState(30)
  const [running, setRunning] = useState(false)
  const [result, setResult] = useState<DrillResult | null>(null)
  const product = products.find((p) => p.id === productId) ?? products[0]

  async function fire(requests: (() => Promise<{ replayed: boolean }>)[]) {
    const t0 = performance.now()
    const settled = await Promise.allSettled(requests.map((r) => r()))
    const counts: Record<string, number> = {}
    for (const s of settled) {
      const k =
        s.status === 'fulfilled' ? (s.value.replayed ? 'REPLAYED' : 'CREATED') : s.reason instanceof ApiError ? s.reason.code : 'ERROR'
      counts[k] = (counts[k] ?? 0) + 1
    }
    return { counts, ms: Math.round(performance.now() - t0) }
  }

  async function rushHour() {
    setRunning(true)
    const available = product.available_qty
    const body = (i: number): CreateOrderInput => ({
      merchant_id: merchantId,
      customer_name: `Rush ${i + 1}`,
      items: [{ product_id: product.id, quantity: 1 }],
    })
    const { counts, ms } = await fire(Array.from({ length: customers }, (_, i) => () => api.placeOrder(body(i), newKey())))
    const expected = Math.min(available, customers)
    setResult({
      title: `Rush hour: ${customers} customers, ${available} × ${product.name} available`,
      expectation: `Exactly ${expected} succeed, ${customers - expected} get INSUFFICIENT_INVENTORY`,
      counts,
      pass: (counts.CREATED ?? 0) === expected && (counts.INSUFFICIENT_INVENTORY ?? 0) === customers - expected,
      ms,
    })
    await onDone()
    setRunning(false)
  }

  async function duplicateStorm() {
    setRunning(true)
    const key = newKey()
    const body: CreateOrderInput = { merchant_id: merchantId, customer_name: 'Impatient tapper', items: [{ product_id: product.id, quantity: 1 }] }
    const { counts, ms } = await fire(Array.from({ length: 10 }, () => () => api.placeOrder(body, key)))
    const ok = product.available_qty >= 1
    setResult({
      title: `Duplicate storm: the same request 10× with one key`,
      expectation: ok ? 'Exactly 1 CREATED and 9 REPLAYED: one order, stock reserved once' : 'Out of stock: all 10 fail, nothing stored',
      counts,
      pass: ok ? counts.CREATED === 1 && counts.REPLAYED === 9 : counts.INSUFFICIENT_INVENTORY === 10,
      ms,
    })
    await onDone()
    setRunning(false)
  }

  return (
    <section className="mt-8 overflow-hidden rounded-2xl border border-chili/30 bg-[linear-gradient(135deg,rgb(226_67_42/0.08),transparent_50%)]">
      <div className="border-b border-chili/20 px-5 py-4">
        <p className="eyebrow text-chili">Reliability drills</p>
        <h2 className="mt-1 font-display text-2xl font-extrabold">Try to break it</h2>
        <p className="mt-1 max-w-3xl text-sm text-steel-400">
          These fire requests in parallel from your browser. Browsers cap parallel connections per host, so this is a
          live demo, not a benchmark. The proof is the Go concurrency tests (100 truly simultaneous orders) and, later, k6.
        </p>
      </div>
      <div className="grid gap-6 p-5 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)]">
        <div className="space-y-4">
          <div>
            <label className="label" htmlFor="d-product">Product</label>
            <select id="d-product" className="field" value={productId} onChange={(e) => setProductId(e.target.value)}>
              {products.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name} ({p.available_qty} available)
                </option>
              ))}
            </select>
          </div>
          <div>
            <label className="label" htmlFor="d-n">Concurrent customers: {customers}</label>
            <input id="d-n" type="range" min={5} max={150} step={5} value={customers} onChange={(e) => setCustomers(Number(e.target.value))} className="w-full accent-[var(--color-chili)]" />
          </div>
          <div className="flex flex-wrap gap-2">
            <button className="btn-primary" disabled={running} onClick={rushHour}>
              Rush hour · {customers} orders
            </button>
            <button className="btn-ghost" disabled={running} onClick={duplicateStorm}>
              Duplicate storm · 10× one key
            </button>
          </div>
        </div>

        <div className="rounded-xl border border-steel-800 bg-steel-950/60 p-4" aria-live="polite">
          {running && <p className="eyebrow animate-pulse">Firing requests…</p>}
          {!running && !result && <p className="text-sm text-steel-500">Run a drill to see the outcome.</p>}
          {!running && result && (
            <div className="animate-rise">
              <div className="flex items-start justify-between gap-3">
                <p className="font-semibold">{result.title}</p>
                <span className={`shrink-0 rounded-md px-2 py-0.5 font-mono text-xs font-bold ${result.pass ? 'bg-basil/20 text-basil' : 'bg-chili/20 text-chili'}`}>
                  {result.pass ? 'PASS' : 'CHECK'}
                </span>
              </div>
              <p className="mt-1 text-sm text-steel-400">Expected: {result.expectation}</p>
              <dl className="mt-4 grid grid-cols-2 gap-2 sm:grid-cols-3">
                {Object.entries(result.counts).map(([k, v]) => (
                  <div key={k} className="rounded-lg border border-steel-800 px-3 py-2">
                    <dt className="font-mono text-[10px] tracking-wider text-steel-500">{k}</dt>
                    <dd className="font-display text-2xl font-extrabold tabular-nums">{v}</dd>
                  </div>
                ))}
              </dl>
              <p className="mt-3 font-mono text-[11px] text-steel-600">{result.ms} ms total in browser</p>
            </div>
          )}
        </div>
      </div>
    </section>
  )
}
