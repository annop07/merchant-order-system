import { useEffect, useRef, type ReactNode } from 'react'

import type { OrderStatus } from '../api/types'
import { STATUS_META } from '../lib/status'

export function StatusBadge({ status }: { status: OrderStatus }) {
  const m = STATUS_META[status]
  return (
    <span className={`inline-flex items-center gap-1.5 font-mono text-[11px] font-medium tracking-wider uppercase ${m.text}`}>
      <span className={`size-1.5 rounded-full ${m.dot}`} />
      {m.label}
    </span>
  )
}

export function Dialog({
  open,
  title,
  onClose,
  children,
}: {
  open: boolean
  title: string
  onClose: () => void
  children: ReactNode
}) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (open && !d.open) d.showModal()
    if (!open && d.open) d.close()
  }, [open])

  return (
    <dialog
      ref={ref}
      onClose={onClose}
      onClick={(e) => e.target === ref.current && onClose()}
      className="m-auto w-[min(440px,calc(100vw-2rem))] rounded-2xl border border-steel-700 bg-steel-900 p-0 text-steel-100 shadow-2xl backdrop:bg-black/60 backdrop:backdrop-blur-sm"
    >
      {open && (
        <div className="p-5">
          <div className="mb-4 flex items-center justify-between">
            <h2 className="font-display text-xl font-bold">{title}</h2>
            <button onClick={onClose} className="text-steel-500 hover:text-steel-100" aria-label="Close">
              ✕
            </button>
          </div>
          {children}
        </div>
      )}
    </dialog>
  )
}

export function EmptyState({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="rounded-2xl border border-dashed border-steel-700 px-6 py-10 text-center">
      <p className="font-display text-lg font-bold text-steel-300">{title}</p>
      {children && <div className="mt-1 text-sm text-steel-500">{children}</div>}
    </div>
  )
}

export function ErrorState({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  return (
    <div role="alert" className="rounded-2xl border border-chili/40 bg-chili/5 px-5 py-4">
      <p className="font-semibold text-chili">Could not load data</p>
      <p className="mt-1 text-sm text-steel-400">{error instanceof Error ? error.message : String(error)}</p>
      {onRetry && (
        <button className="btn-ghost mt-3 py-1 text-xs" onClick={onRetry}>
          Try again
        </button>
      )}
    </div>
  )
}
