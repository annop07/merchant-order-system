import { Fragment, useState } from 'react'

import { useOrderHistory, useOrderStats } from '../api/hooks'
import { ORDER_STATUSES, type Order, type OrderStatus } from '../api/types'
import { PageHeader } from '../components/Layout'
import { EmptyState, ErrorState, StatusBadge } from '../components/ui'
import { STATUS_META } from '../lib/status'
import { formatDateTime, formatMoney, ticketNo } from '../lib/format'

export function HistoryPage() {
  const [status, setStatus] = useState<OrderStatus | undefined>()
  const history = useOrderHistory(status)
  const stats = useOrderStats()
  const [open, setOpen] = useState<string | null>(null)

  const orders = history.data?.pages.flatMap((p) => p.data) ?? []

  return (
    <>
      <PageHeader eyebrow="All time" title="Order history" />

      {/* Stats strip */}
      <div className="mb-6 grid grid-cols-2 gap-px overflow-hidden rounded-2xl border border-steel-800 bg-steel-800 sm:grid-cols-4 lg:grid-cols-8">
        <div className="col-span-2 bg-steel-900 p-4 sm:col-span-4 lg:col-span-1">
          <p className="eyebrow">Revenue</p>
          <p className="mt-2 font-display text-2xl font-extrabold tabular-nums">
            {stats.data ? formatMoney(stats.data.completed_revenue_satang) : '–'}
          </p>
          <p className="text-[11px] text-steel-500">completed orders</p>
        </div>
        {ORDER_STATUSES.map((s) => (
          <button
            key={s}
            onClick={() => setStatus(status === s ? undefined : s)}
            aria-pressed={status === s}
            className={`bg-steel-900 p-4 text-left transition hover:bg-steel-850 ${status === s ? 'bg-steel-850 ring-1 ring-mustard ring-inset' : ''}`}
          >
            <StatusBadge status={s} />
            <p className="mt-2 font-display text-2xl font-extrabold tabular-nums">{stats.data?.count_by_status[s] ?? '–'}</p>
          </button>
        ))}
      </div>

      <div className="mb-4 flex items-center justify-between">
        <p className="text-sm text-steel-400">
          {status ? (
            <>
              Showing <span className={STATUS_META[status].text}>{STATUS_META[status].label.toLowerCase()}</span> orders ·{' '}
              <button className="underline underline-offset-4 hover:text-steel-100" onClick={() => setStatus(undefined)}>
                show all
              </button>
            </>
          ) : (
            'Showing all orders, newest first. Click a status above to filter.'
          )}
        </p>
      </div>

      {history.error && <ErrorState error={history.error} onRetry={() => history.refetch()} />}
      {history.isSuccess && orders.length === 0 && <EmptyState title="No orders match" />}

      {orders.length > 0 && (
        <div className="panel overflow-x-auto">
          <table className="w-full min-w-[720px] text-left text-sm">
            <thead>
              <tr className="border-b border-steel-800 font-mono text-[11px] tracking-[0.14em] text-steel-500 uppercase">
                <th className="px-5 py-3 font-medium">Ticket</th>
                <th className="px-3 py-3 font-medium">Placed</th>
                <th className="px-3 py-3 font-medium">Customer</th>
                <th className="px-3 py-3 font-medium">Items</th>
                <th className="px-3 py-3 text-right font-medium">Total</th>
                <th className="px-5 py-3 font-medium">Status</th>
              </tr>
            </thead>
            <tbody>
              {orders.map((o) => (
                <Fragment key={o.id}>
                  <tr
                    onClick={() => setOpen(open === o.id ? null : o.id)}
                    className="cursor-pointer border-b border-steel-800/60 hover:bg-steel-850/60"
                    aria-expanded={open === o.id}
                  >
                    <td className="px-5 py-3 font-mono font-bold">{ticketNo(o.order_number)}</td>
                    <td className="px-3 py-3 font-mono text-xs text-steel-400">{formatDateTime(o.created_at)}</td>
                    <td className="px-3 py-3">{o.customer_name}</td>
                    <td className="max-w-[280px] truncate px-3 py-3 text-steel-400">
                      {o.items.map((i) => `${i.quantity}× ${i.product_name}`).join(', ')}
                    </td>
                    <td className="px-3 py-3 text-right font-mono tabular-nums">{formatMoney(o.subtotal_satang)}</td>
                    <td className="px-5 py-3">
                      <StatusBadge status={o.status} />
                    </td>
                  </tr>
                  {open === o.id && (
                    <tr className="border-b border-steel-800/60 bg-steel-950/50">
                      <td colSpan={6} className="px-5 py-4">
                        <OrderDetail order={o} />
                      </td>
                    </tr>
                  )}
                </Fragment>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <div className="mt-5 flex justify-center">
        {history.hasNextPage && (
          <button className="btn-ghost" disabled={history.isFetchingNextPage} onClick={() => history.fetchNextPage()}>
            {history.isFetchingNextPage ? 'Loading…' : 'Load older orders'}
          </button>
        )}
        {history.isSuccess && !history.hasNextPage && orders.length > 0 && (
          <p className="eyebrow">End of history · {orders.length} orders</p>
        )}
      </div>
    </>
  )
}

function OrderDetail({ order: o }: { order: Order }) {
  return (
    <div className="grid gap-6 md:grid-cols-[1fr_auto]">
      <div>
        <ul className="space-y-1 font-mono text-xs">
          {o.items.map((i) => (
            <li key={i.product_id} className="flex gap-3">
              <span className="w-8 text-steel-400">{i.quantity}×</span>
              <span className="flex-1 font-sans text-sm">{i.product_name}</span>
              <span className="text-steel-500">@ {formatMoney(i.unit_price_satang)}</span>
              <span className="w-24 text-right">{formatMoney(i.line_total_satang)}</span>
            </li>
          ))}
        </ul>
        {o.note && <p className="mt-3 text-sm text-steel-400">Note: {o.note}</p>}
        {o.status_reason && (
          <p className="mt-2 text-sm">
            <span className="text-steel-500">Reason: </span>
            {o.status_reason}
          </p>
        )}
      </div>
      <dl className="grid grid-cols-[auto_auto] gap-x-4 gap-y-1 font-mono text-[11px] text-steel-400">
        <dt className="text-steel-600">created</dt>
        <dd>{formatDateTime(o.created_at)}</dd>
        <dt className="text-steel-600">updated</dt>
        <dd>{formatDateTime(o.updated_at)}</dd>
        {o.completed_at && (
          <>
            <dt className="text-steel-600">completed</dt>
            <dd>{formatDateTime(o.completed_at)}</dd>
          </>
        )}
        <dt className="text-steel-600">id</dt>
        <dd className="select-all">{o.id}</dd>
      </dl>
    </div>
  )
}
