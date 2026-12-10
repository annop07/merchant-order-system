import { useState, type FormEvent } from 'react'

import { useAdjustStock, useCreateProduct, useProducts, useUpdateProduct } from '../api/hooks'
import type { Product } from '../api/types'
import { PageHeader } from '../components/Layout'
import { useToast } from '../components/toast-context'
import { Dialog, EmptyState, ErrorState } from '../components/ui'
import { formatMoney, parseBahtToSatang, satangToBahtInput } from '../lib/format'

export function ProductsPage() {
  const products = useProducts(true)
  const [creating, setCreating] = useState(false)
  const [editing, setEditing] = useState<Product | null>(null)
  const [adjusting, setAdjusting] = useState<Product | null>(null)

  return (
    <>
      <PageHeader eyebrow="Menu & inventory" title="Products">
        <button className="btn-primary" onClick={() => setCreating(true)}>
          + New product
        </button>
      </PageHeader>

      <p className="mb-5 max-w-2xl text-sm text-steel-400">
        <b className="text-steel-200">Available</b> = on hand − reserved. Stock is reserved the moment a customer orders
        and leaves on-hand when cooking starts, so the shaded part of each bar is promised to open orders.
      </p>

      {products.error && <ErrorState error={products.error} onRetry={() => products.refetch()} />}
      {products.data?.length === 0 && (
        <EmptyState title="No products yet">Add your first dish to start taking orders.</EmptyState>
      )}

      {!!products.data?.length && (
        <div className="panel overflow-x-auto">
          <table className="w-full min-w-[760px] text-left text-sm">
            <thead>
              <tr className="border-b border-steel-800 font-mono text-[11px] tracking-[0.14em] text-steel-500 uppercase">
                <th className="px-5 py-3 font-medium">Product</th>
                <th className="px-3 py-3 text-right font-medium">Price</th>
                <th className="px-3 py-3 font-medium">Stock</th>
                <th className="px-3 py-3 text-right font-medium">Available</th>
                <th className="px-3 py-3 font-medium">Status</th>
                <th className="px-5 py-3" />
              </tr>
            </thead>
            <tbody>
              {products.data.map((p, i) => (
                <tr
                  key={p.id}
                  className="animate-rise border-b border-steel-800/60 last:border-0 hover:bg-steel-850/60"
                  style={{ animationDelay: `${Math.min(i, 10) * 30}ms` }}
                >
                  <td className="px-5 py-3.5">
                    <p className={`font-semibold ${p.is_active ? '' : 'text-steel-500 line-through'}`}>{p.name}</p>
                    <p className="font-mono text-[11px] text-steel-500">{p.sku}</p>
                  </td>
                  <td className="px-3 py-3.5 text-right font-mono tabular-nums">{formatMoney(p.price_satang)}</td>
                  <td className="px-3 py-3.5">
                    <StockBar product={p} />
                  </td>
                  <td
                    className={`px-3 py-3.5 text-right font-display text-xl font-bold tabular-nums ${
                      p.available_qty === 0 ? 'text-chili' : p.available_qty <= 5 ? 'text-mustard' : ''
                    }`}
                  >
                    {p.available_qty}
                  </td>
                  <td className="px-3 py-3.5">
                    <ActiveToggle product={p} />
                  </td>
                  <td className="px-5 py-3.5">
                    <div className="flex justify-end gap-2">
                      <button className="btn-ghost px-2.5 py-1 text-xs" onClick={() => setAdjusting(p)}>
                        Adjust stock
                      </button>
                      <button className="btn-ghost px-2.5 py-1 text-xs" onClick={() => setEditing(p)}>
                        Edit
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <CreateDialog open={creating} onClose={() => setCreating(false)} />
      {editing && <EditDialog product={editing} onClose={() => setEditing(null)} />}
      {adjusting && <AdjustDialog product={adjusting} onClose={() => setAdjusting(null)} />}
    </>
  )
}

function StockBar({ product: p }: { product: Product }) {
  const reservedPct = p.on_hand_qty ? (p.reserved_qty / p.on_hand_qty) * 100 : 0
  return (
    <div className="w-44">
      <div className="flex h-2 overflow-hidden rounded-full bg-steel-800" aria-hidden>
        <div
          className="h-full bg-[repeating-linear-gradient(135deg,var(--color-mustard)_0_4px,#b9861c_4px_8px)] transition-all"
          style={{ width: `${reservedPct}%` }}
        />
        <div className="h-full flex-1 bg-steel-500/60" style={{ opacity: p.available_qty ? 1 : 0 }} />
      </div>
      <p className="mt-1 font-mono text-[11px] text-steel-500 tabular-nums">
        {p.on_hand_qty} on hand · <span className="text-mustard">{p.reserved_qty} reserved</span>
      </p>
    </div>
  )
}

function ActiveToggle({ product: p }: { product: Product }) {
  const update = useUpdateProduct()
  return (
    <button
      role="switch"
      aria-checked={p.is_active}
      aria-label={`${p.name} is ${p.is_active ? 'on sale' : 'hidden'}`}
      disabled={update.isPending}
      onClick={() => update.mutate({ id: p.id, input: { is_active: !p.is_active } })}
      className="group flex items-center gap-2 text-xs disabled:opacity-50"
    >
      <span className={`relative h-5 w-9 rounded-full transition ${p.is_active ? 'bg-basil' : 'bg-steel-700'}`}>
        <span
          className={`absolute top-0.5 size-4 rounded-full bg-paper shadow transition-all ${p.is_active ? 'left-[18px]' : 'left-0.5'}`}
        />
      </span>
      <span className={p.is_active ? 'text-steel-200' : 'text-steel-500'}>{p.is_active ? 'On sale' : 'Hidden'}</span>
    </button>
  )
}

function CreateDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const create = useCreateProduct()
  const toast = useToast()
  const [form, setForm] = useState({ sku: '', name: '', price: '', stock: '0' })
  const price = parseBahtToSatang(form.price)
  const stock = Number(form.stock)
  const valid = form.sku.trim() && form.name.trim() && price !== null && Number.isInteger(stock) && stock >= 0

  function submit(e: FormEvent) {
    e.preventDefault()
    if (!valid || price === null) return
    create.mutate(
      { sku: form.sku.trim(), name: form.name.trim(), price_satang: price, initial_stock: stock },
      {
        onSuccess: (p) => {
          toast.success(`${p.name} added`, `${p.on_hand_qty} in stock`)
          setForm({ sku: '', name: '', price: '', stock: '0' })
          onClose()
        },
      },
    )
  }

  return (
    <Dialog open={open} onClose={onClose} title="New product">
      <form onSubmit={submit} className="grid grid-cols-2 gap-4">
        <div className="col-span-2">
          <label className="label" htmlFor="p-name">Name</label>
          <input id="p-name" className="field" value={form.name} maxLength={200} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="Pad Kra Pao Moo Krob" />
        </div>
        <div>
          <label className="label" htmlFor="p-sku">SKU</label>
          <input id="p-sku" className="field font-mono uppercase" value={form.sku} maxLength={64} onChange={(e) => setForm({ ...form, sku: e.target.value.toUpperCase() })} placeholder="KAPRAO-MK" />
        </div>
        <div>
          <label className="label" htmlFor="p-price">Price (฿)</label>
          <input id="p-price" className="field font-mono" inputMode="decimal" value={form.price} onChange={(e) => setForm({ ...form, price: e.target.value })} placeholder="65.00" />
          {form.price && price === null && <p className="mt-1 text-xs text-chili">Up to 2 decimals</p>}
        </div>
        <div>
          <label className="label" htmlFor="p-stock">Initial stock</label>
          <input id="p-stock" className="field font-mono" type="number" min={0} max={100000} value={form.stock} onChange={(e) => setForm({ ...form, stock: e.target.value })} />
        </div>
        <div className="col-span-2 mt-2 flex justify-end gap-2">
          <button type="button" className="btn-ghost" onClick={onClose}>Cancel</button>
          <button className="btn-primary" disabled={!valid || create.isPending}>
            {create.isPending ? 'Saving…' : 'Add product'}
          </button>
        </div>
      </form>
    </Dialog>
  )
}

function EditDialog({ product, onClose }: { product: Product; onClose: () => void }) {
  const update = useUpdateProduct()
  const [name, setName] = useState(product.name)
  const [price, setPrice] = useState(satangToBahtInput(product.price_satang))
  const satang = parseBahtToSatang(price)

  function submit(e: FormEvent) {
    e.preventDefault()
    if (satang === null || !name.trim()) return
    update.mutate({ id: product.id, input: { name: name.trim(), price_satang: satang } }, { onSuccess: onClose })
  }

  return (
    <Dialog open onClose={onClose} title={`Edit ${product.sku}`}>
      <form onSubmit={submit} className="space-y-4">
        <div>
          <label className="label" htmlFor="e-name">Name</label>
          <input id="e-name" className="field" value={name} maxLength={200} onChange={(e) => setName(e.target.value)} />
        </div>
        <div>
          <label className="label" htmlFor="e-price">Price (฿)</label>
          <input id="e-price" className="field font-mono" inputMode="decimal" value={price} onChange={(e) => setPrice(e.target.value)} />
        </div>
        <p className="text-xs text-steel-500">Orders already placed keep the name and price they were sold at.</p>
        <div className="flex justify-end gap-2">
          <button type="button" className="btn-ghost" onClick={onClose}>Cancel</button>
          <button className="btn-primary" disabled={satang === null || !name.trim() || update.isPending}>
            {update.isPending ? 'Saving…' : 'Save'}
          </button>
        </div>
      </form>
    </Dialog>
  )
}

const ADJUST_REASONS = ['Delivery received', 'Wastage', 'Stock count correction']

function AdjustDialog({ product, onClose }: { product: Product; onClose: () => void }) {
  const adjust = useAdjustStock()
  const toast = useToast()
  const [delta, setDelta] = useState(10)
  const [reason, setReason] = useState(ADJUST_REASONS[0])
  const after = product.on_hand_qty + delta
  const belowReserved = after < product.reserved_qty

  function submit(e: FormEvent) {
    e.preventDefault()
    adjust.mutate(
      { id: product.id, delta, reason: reason.trim() },
      {
        onSuccess: (p) => {
          toast.success(`${p.name}: ${p.on_hand_qty} on hand`, `${delta > 0 ? '+' : ''}${delta} · ${reason}`)
          onClose()
        },
      },
    )
  }

  return (
    <Dialog open onClose={onClose} title={`Adjust stock · ${product.name}`}>
      <form onSubmit={submit}>
        <div className="flex items-center justify-center gap-3">
          {[-10, -1].map((d) => (
            <button key={d} type="button" className="btn-ghost w-12 font-mono" onClick={() => setDelta((x) => x + d)}>{d}</button>
          ))}
          <input
            aria-label="Change in stock"
            type="number"
            className="field w-24 text-center font-display text-2xl font-bold"
            value={delta}
            onChange={(e) => setDelta(Math.trunc(Number(e.target.value) || 0))}
          />
          {[1, 10].map((d) => (
            <button key={d} type="button" className="btn-ghost w-12 font-mono" onClick={() => setDelta((x) => x + d)}>+{d}</button>
          ))}
        </div>
        <p className="mt-3 text-center font-mono text-xs text-steel-400">
          on hand {product.on_hand_qty} → <span className={belowReserved ? 'text-chili' : 'text-steel-100'}>{after}</span>
          {product.reserved_qty > 0 && <> · {product.reserved_qty} reserved</>}
        </p>
        {belowReserved && (
          <p className="mt-2 text-center text-xs text-chili">
            Can't go below what open orders have reserved. The server will refuse this.
          </p>
        )}

        <label className="label mt-5" htmlFor="a-reason">Reason</label>
        <div className="mb-2 flex flex-wrap gap-2">
          {ADJUST_REASONS.map((r) => (
            <button
              key={r}
              type="button"
              onClick={() => setReason(r)}
              className={`rounded-full border px-3 py-1 text-xs ${reason === r ? 'border-mustard bg-mustard/15 text-mustard' : 'border-steel-700 text-steel-300'}`}
            >
              {r}
            </button>
          ))}
        </div>
        <input id="a-reason" className="field" maxLength={200} value={reason} onChange={(e) => setReason(e.target.value)} />

        <div className="mt-5 flex justify-end gap-2">
          <button type="button" className="btn-ghost" onClick={onClose}>Cancel</button>
          {/* Deliberately not disabled when below reserved: the server is the source of truth. */}
          <button className="btn-primary" disabled={delta === 0 || !reason.trim() || adjust.isPending}>
            {adjust.isPending ? 'Saving…' : 'Apply'}
          </button>
        </div>
      </form>
    </Dialog>
  )
}
