import { Link } from 'react-router-dom'

import { BOARD_COLUMNS, BOARD_COLUMN_LIMIT, useBoardOrders, useOrderStats } from '../api/hooks'
import { PageHeader } from '../components/Layout'
import { Ticket } from '../components/Ticket'
import { ErrorState } from '../components/ui'
import { STATUS_META } from '../lib/status'
import { useNow } from '../lib/useNow'
import { ageLevel } from '../lib/format'

const COLUMN_HINT = {
  CREATED: 'Waiting for you to accept',
  ACCEPTED: 'Accepted, not started',
  PREPARING: 'On the stove',
  READY: 'Waiting for pickup',
} as const

export function BoardPage() {
  const results = useBoardOrders()
  const stats = useOrderStats()
  const now = useNow()

  // True totals come from /orders/stats; a column only loads its oldest 100 tickets.
  const total = (status: (typeof BOARD_COLUMNS)[number], loaded: number) =>
    Math.max(stats.data?.count_by_status[status] ?? 0, loaded)
  const all = results.flatMap((r) => r.data?.data ?? [])
  const open = BOARD_COLUMNS.reduce((n, s, i) => n + total(s, results[i].data?.data.length ?? 0), 0)
  const late = all.filter((o) => ageLevel(o.created_at, now) === 'late').length
  const firstError = results.find((r) => r.error)

  return (
    <>
      <PageHeader eyebrow={`Service · ${new Date(now).toLocaleDateString('en-GB', { weekday: 'long', day: 'numeric', month: 'long' })}`} title="Order board">
        <div className="flex gap-6 font-mono text-xs">
          <Stat label="Open" value={open} />
          <Stat label="Over 10 min" value={late} tone={late > 0 ? 'text-chili' : undefined} />
        </div>
      </PageHeader>

      {firstError && <ErrorState error={firstError.error} onRetry={() => results.forEach((r) => r.refetch())} />}

      <div className="grid grid-cols-1 gap-5 md:grid-cols-2 xl:grid-cols-4">
        {BOARD_COLUMNS.map((status, i) => {
          const q = results[i]
          // First in, first cooked. The API returns the oldest first; order_number
          // breaks ties between orders created in the same instant.
          const orders = [...(q.data?.data ?? [])].sort((a, b) => a.order_number - b.order_number)
          const count = total(status, orders.length)
          const hidden = count - orders.length
          return (
            <section key={status} aria-labelledby={`col-${status}`} className="min-w-0">
              <div className="rail flex items-center justify-between rounded-md px-3 py-2">
                <h2 id={`col-${status}`} className="flex items-center gap-2 font-display text-base font-bold">
                  <span className={`size-2 rounded-full ${STATUS_META[status].dot}`} />
                  {STATUS_META[status].label}
                </h2>
                <span className="rounded bg-steel-950/60 px-2 py-0.5 font-mono text-xs tabular-nums">
                  {q.isPending ? '–' : count}
                </span>
              </div>
              <p className="mt-2 mb-4 px-1 text-xs text-steel-500">{COLUMN_HINT[status as keyof typeof COLUMN_HINT]}</p>

              <div className="flex flex-col gap-5 px-1">
                {q.isPending &&
                  Array.from({ length: 2 }).map((_, k) => (
                    <div key={k} className="h-40 animate-pulse rounded-md bg-steel-850" />
                  ))}
                {orders.map((o, idx) => (
                  <Ticket key={o.id} order={o} now={now} index={idx} />
                ))}
                {hidden > 0 && orders.length >= BOARD_COLUMN_LIMIT && (
                  <p className="rounded-md border border-dashed border-steel-700 px-4 py-3 text-center text-xs text-steel-400">
                    +{hidden} newer {hidden === 1 ? 'order' : 'orders'} not shown. Clear the oldest first.
                  </p>
                )}
                {!q.isPending && orders.length === 0 && (
                  <div className="rounded-md border border-dashed border-steel-800 px-4 py-8 text-center text-xs text-steel-600">
                    {status === 'CREATED' ? (
                      <>
                        No new orders.{' '}
                        <Link to="/simulator" className="text-steel-400 underline underline-offset-4 hover:text-steel-100">
                          Place a test order
                        </Link>
                      </>
                    ) : (
                      'Nothing here'
                    )}
                  </div>
                )}
              </div>
            </section>
          )
        })}
      </div>
    </>
  )
}

function Stat({ label, value, tone }: { label: string; value: number; tone?: string }) {
  return (
    <div className="text-right">
      <p className={`font-display text-3xl leading-none font-extrabold tabular-nums ${tone ?? 'text-steel-100'}`}>{value}</p>
      <p className="mt-1 tracking-widest text-steel-500 uppercase">{label}</p>
    </div>
  )
}
