import { useState } from 'react'

import { useTransition } from '../api/hooks'
import type { Order, OrderAction } from '../api/types'
import { ageLevel, formatElapsed, formatMoney, formatTime, ticketNo } from '../lib/format'
import { ACTION_LABEL, STATUS_META, isDestructive } from '../lib/status'
import { Dialog } from './ui'

const AGE_STYLE = {
  fresh: 'text-ink-soft',
  warm: 'text-[#a86c00]',
  late: 'text-chili animate-pulse',
}

const REASONS: Record<'reject' | 'cancel', string[]> = {
  reject: ['Out of stock', 'Kitchen too busy', 'Closing soon'],
  cancel: ['Customer request', 'Ingredient ran out', 'Rider unavailable'],
}

/** An order rendered as a kitchen ticket. Buttons come from the API's allowed_actions. */
export function Ticket({ order, now, index }: { order: Order; now: number; index: number }) {
  const transition = useTransition()
  const [confirm, setConfirm] = useState<'reject' | 'cancel' | null>(null)
  const [reason, setReason] = useState('')

  const forward = order.allowed_actions.filter((a) => !isDestructive(a))
  const destructive = order.allowed_actions.filter(isDestructive) as ('reject' | 'cancel')[]
  const age = ageLevel(order.created_at, now)
  const busy = transition.isPending

  function run(action: OrderAction, why?: string) {
    transition.mutate({ orderId: order.id, action, reason: why }, { onSuccess: () => setConfirm(null) })
  }

  return (
    <article
      className="ticket-shadow animate-print"
      style={{ animationDelay: `${Math.min(index, 8) * 70}ms` }}
      aria-label={`Order ${ticketNo(order.order_number)}`}
    >
      <div className="ticket rounded-t-md">
        <div className={`h-1 ${STATUS_META[order.status].dot}`} />
        <div className="px-4 pt-3">
          <header className="flex items-start justify-between gap-2">
            <div>
              <p className="font-mono text-lg leading-none font-bold tracking-tight">{ticketNo(order.order_number)}</p>
              <p className="mt-1.5 text-sm leading-tight font-semibold">{order.customer_name}</p>
            </div>
            <div className="text-right">
              <p className={`font-mono text-base leading-none font-bold tabular-nums ${AGE_STYLE[age]}`}>
                {formatElapsed(order.created_at, now)}
              </p>
              <p className="mt-1.5 font-mono text-[10px] text-ink-soft">in {formatTime(order.created_at)}</p>
            </div>
          </header>

          <div className="rule-dashed my-3" />
          <ul className="space-y-1.5">
            {order.items.map((it) => (
              <li key={it.product_id} className="flex items-baseline gap-2 text-sm">
                <span className="w-7 shrink-0 font-mono font-bold">{it.quantity}×</span>
                <span className="flex-1 leading-snug">{it.product_name}</span>
              </li>
            ))}
          </ul>
          {order.note && (
            <p className="mt-3 rounded border border-ink/20 bg-ink/[0.04] px-2 py-1.5 text-xs">
              <span className="font-mono font-bold tracking-wider">NOTE </span>
              {order.note}
            </p>
          )}
          <div className="rule-dashed my-3" />
          <div className="flex items-baseline justify-between font-mono text-xs">
            <span className="tracking-widest text-ink-soft">TOTAL</span>
            <span className="text-sm font-bold">{formatMoney(order.subtotal_satang)}</span>
          </div>

          {(forward.length > 0 || destructive.length > 0) && (
            <div className="mt-3 flex items-center gap-2">
              {forward.map((a) => (
                <button
                  key={a}
                  disabled={busy}
                  onClick={() => run(a)}
                  className="flex-1 rounded-md bg-ink px-3 py-2 text-sm font-semibold text-paper transition hover:bg-[#3a332a] active:translate-y-px disabled:opacity-50"
                >
                  {busy && transition.variables?.action === a ? '…' : ACTION_LABEL[a]}
                </button>
              ))}
              {destructive.map((a) => (
                <button
                  key={a}
                  disabled={busy}
                  onClick={() => {
                    setReason('')
                    setConfirm(a)
                  }}
                  className="rounded-md px-2 py-2 text-xs font-semibold text-ink-soft underline decoration-dotted underline-offset-4 hover:text-chili disabled:opacity-50"
                >
                  {ACTION_LABEL[a]}
                </button>
              ))}
            </div>
          )}
        </div>
      </div>

      <Dialog
        open={confirm !== null}
        onClose={() => setConfirm(null)}
        title={`${confirm === 'reject' ? 'Reject' : 'Cancel'} ${ticketNo(order.order_number)}?`}
      >
        <p className="text-sm text-steel-400">
          The {order.items.reduce((n, i) => n + i.quantity, 0)} reserved item(s) go back into available stock. This
          can't be undone.
        </p>
        <div className="mt-4 flex flex-wrap gap-2">
          {confirm &&
            REASONS[confirm].map((r) => (
              <button
                key={r}
                type="button"
                onClick={() => setReason(r)}
                className={`rounded-full border px-3 py-1 text-xs transition ${
                  reason === r ? 'border-mustard bg-mustard/15 text-mustard' : 'border-steel-700 text-steel-300 hover:border-steel-500'
                }`}
              >
                {r}
              </button>
            ))}
        </div>
        <label className="label mt-4" htmlFor={`reason-${order.id}`}>
          Reason (optional)
        </label>
        <textarea
          id={`reason-${order.id}`}
          className="field min-h-20"
          maxLength={500}
          value={reason}
          onChange={(e) => setReason(e.target.value)}
        />
        <div className="mt-5 flex justify-end gap-2">
          <button className="btn-ghost" onClick={() => setConfirm(null)}>
            Keep order
          </button>
          <button className="btn-primary" disabled={busy} onClick={() => confirm && run(confirm, reason.trim() || undefined)}>
            {busy ? 'Working…' : confirm === 'reject' ? 'Reject order' : 'Cancel order'}
          </button>
        </div>
      </Dialog>
    </article>
  )
}
