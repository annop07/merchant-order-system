import { useState } from 'react'

import { useOutboxEvents, useOutboxStats, useRetryEvent } from '../api/hooks'
import type { EventState, OutboxEvent } from '../api/types'
import { PageHeader } from '../components/Layout'
import { EmptyState, ErrorState } from '../components/ui'
import { formatTime, ticketNo } from '../lib/format'
import { useNow } from '../lib/useNow'

const STATE_STYLE: Record<EventState, { label: string; cls: string }> = {
  pending: { label: 'Pending', cls: 'bg-steel-700/60 text-steel-200' },
  retrying: { label: 'Retrying', cls: 'bg-mustard/20 text-mustard' },
  published: { label: 'Delivered', cls: 'bg-basil/15 text-basil' },
  dead_lettered: { label: 'Dead letter', cls: 'bg-chili/20 text-chili' },
}

const FILTERS: (EventState | undefined)[] = [undefined, 'pending', 'retrying', 'published', 'dead_lettered']

// If something has waited this long, the worker is probably not running.
const STALL_SECONDS = 10

export function EventsPage() {
  const [filter, setFilter] = useState<EventState | undefined>()
  const stats = useOutboxStats()
  const events = useOutboxEvents(filter)
  const s = stats.data
  const stalled = (s?.oldest_pending_age_seconds ?? 0) > STALL_SECONDS && (s?.pending ?? 0) > 0

  return (
    <>
      <PageHeader eyebrow="Transactional outbox · background worker" title="Event pipeline" />

      {/* Pipeline diagram with live counts */}
      <div className="panel mb-6 grid items-stretch gap-px overflow-hidden lg:grid-cols-[1fr_auto_1fr_auto_1fr]">
        <Stage
          title="Outbox table"
          caption="Written in the same transaction as the order change"
          value={s?.pending}
          unit="waiting"
          tone={stalled ? 'text-chili' : undefined}
          extra={
            s?.oldest_pending_age_seconds != null && s.pending > 0
              ? `oldest ${Math.round(s.oldest_pending_age_seconds)}s`
              : 'nothing waiting'
          }
        />
        <Arrow />
        <Stage
          title="Worker"
          caption="SKIP LOCKED claim · backoff with jitter · dead-letter"
          value={s?.retrying}
          unit="retrying"
          tone={(s?.retrying ?? 0) > 0 ? 'text-mustard' : undefined}
          extra={`${s?.dead_lettered ?? '–'} dead-lettered`}
          extraTone={(s?.dead_lettered ?? 0) > 0 ? 'text-chili' : undefined}
        />
        <Arrow />
        <Stage
          title="Notification service"
          caption="Idempotent consumer: de-duplicates by event ID"
          value={s?.published}
          unit="delivered"
          tone="text-basil"
          extra={`${s?.duplicates_absorbed ?? 0} duplicate deliveries absorbed`}
        />
      </div>

      {stalled && (
        <div role="alert" className="mb-6 rounded-xl border border-chili/40 bg-chili/10 px-4 py-3 text-sm">
          <b className="text-chili">Events are piling up.</b>{' '}
          <span className="text-steel-300">
            The oldest has waited {Math.round(s!.oldest_pending_age_seconds!)}s. Is the worker running? Nothing is lost:
            events stay in the outbox until a worker delivers them.
          </span>
        </div>
      )}

      <div className="mb-6 grid grid-cols-2 gap-3 sm:grid-cols-4">
        <Metric label="Delivery lag p50" value={fmtMs(s?.lag_p50_ms)} />
        <Metric label="Delivery lag p95" value={fmtMs(s?.lag_p95_ms)} />
        <Metric label="Retrying now" value={s ? String(s.retrying) : '–'} />
        <Metric label="Dead letters" value={s ? String(s.dead_lettered) : '–'} tone={(s?.dead_lettered ?? 0) > 0 ? 'text-chili' : undefined} />
      </div>
      <p className="-mt-3 mb-6 text-xs text-steel-500">
        Lag = time from the order change committing to the notification service accepting the event (last 200 events).
      </p>

      <div className="mb-4 flex flex-wrap gap-2" role="tablist" aria-label="Filter events">
        {FILTERS.map((f) => (
          <button
            key={f ?? 'all'}
            role="tab"
            aria-selected={filter === f}
            onClick={() => setFilter(f)}
            className={`rounded-full border px-3 py-1 text-xs transition ${
              filter === f ? 'border-mustard bg-mustard/15 text-mustard' : 'border-steel-700 text-steel-400 hover:text-steel-100'
            }`}
          >
            {f ? STATE_STYLE[f].label : 'All'}
          </button>
        ))}
      </div>

      {(stats.error || events.error) && <ErrorState error={stats.error ?? events.error} />}
      {events.isSuccess && events.data.length === 0 && (
        <EmptyState title="No events here">Every order change creates one. Try the board or the simulator.</EmptyState>
      )}
      {!!events.data?.length && <EventTable events={events.data} />}
    </>
  )
}

function EventTable({ events }: { events: OutboxEvent[] }) {
  const now = useNow()
  const retry = useRetryEvent()
  return (
    <div className="panel overflow-x-auto">
      <table className="w-full min-w-[860px] text-left text-sm">
        <thead>
          <tr className="border-b border-steel-800 font-mono text-[11px] tracking-[0.14em] text-steel-500 uppercase">
            <th className="px-5 py-3 font-medium">Seq</th>
            <th className="px-3 py-3 font-medium">Order</th>
            <th className="px-3 py-3 font-medium">Event</th>
            <th className="px-3 py-3 font-medium">State</th>
            <th className="px-3 py-3 text-right font-medium">Attempts</th>
            <th className="px-3 py-3 font-medium">Timing</th>
            <th className="px-5 py-3 font-medium">Last error</th>
          </tr>
        </thead>
        <tbody>
          {events.map((e) => (
            <tr key={e.id} className="border-b border-steel-800/60 last:border-0 hover:bg-steel-850/60">
              <td className="px-5 py-2.5 font-mono text-xs text-steel-500">{e.sequence_no}</td>
              <td className="px-3 py-2.5 font-mono font-bold">{ticketNo(e.order_number)}</td>
              <td className="px-3 py-2.5 font-mono text-xs">{e.event_type}</td>
              <td className="px-3 py-2.5">
                <span className={`rounded px-2 py-0.5 font-mono text-[11px] font-semibold ${STATE_STYLE[e.state].cls}`}>
                  {STATE_STYLE[e.state].label}
                </span>
              </td>
              <td className="px-3 py-2.5 text-right font-mono tabular-nums">{e.attempts}</td>
              <td className="px-3 py-2.5 font-mono text-[11px] text-steel-400">{timing(e, now)}</td>
              <td className="max-w-[280px] px-5 py-2.5">
                <div className="flex items-center gap-3">
                  <span className="truncate text-xs text-steel-400" title={e.last_error}>
                    {e.last_error ?? '—'}
                  </span>
                  {e.state === 'dead_lettered' && (
                    <button
                      className="btn-ghost ml-auto shrink-0 px-2 py-0.5 text-xs"
                      disabled={retry.isPending}
                      onClick={() => retry.mutate(e.id)}
                    >
                      Re-queue
                    </button>
                  )}
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function timing(e: OutboxEvent, now: number): string {
  if (e.published_at) {
    const ms = Date.parse(e.published_at) - Date.parse(e.occurred_at)
    return `delivered ${formatTime(e.published_at)} · +${fmtMs(ms)}`
  }
  if (e.failed_at) return `gave up ${formatTime(e.failed_at)}`
  const wait = Math.round((Date.parse(e.next_attempt_at) - now) / 1000)
  return wait > 0 ? `next try in ${wait}s` : `due · waited ${Math.round((now - Date.parse(e.occurred_at)) / 1000)}s`
}

function fmtMs(ms?: number): string {
  if (ms == null) return '–'
  if (ms < 1000) return `${Math.round(ms)} ms`
  return `${(ms / 1000).toFixed(1)} s`
}

function Stage(props: {
  title: string
  caption: string
  value?: number
  unit: string
  tone?: string
  extra: string
  extraTone?: string
}) {
  return (
    <div className="bg-steel-900 p-5">
      <p className="eyebrow">{props.title}</p>
      <p className={`mt-2 font-display text-4xl leading-none font-extrabold tabular-nums ${props.tone ?? 'text-steel-100'}`}>
        {props.value ?? '–'}
        <span className="ml-2 font-sans text-sm font-medium text-steel-500">{props.unit}</span>
      </p>
      <p className={`mt-2 font-mono text-[11px] ${props.extraTone ?? 'text-steel-400'}`}>{props.extra}</p>
      <p className="mt-3 text-xs text-steel-500">{props.caption}</p>
    </div>
  )
}

function Arrow() {
  return (
    <div className="hidden items-center bg-steel-900 px-1 text-steel-600 lg:flex" aria-hidden>
      <svg width="28" height="14" viewBox="0 0 28 14" fill="none">
        <path d="M0 7h24M19 2l5 5-5 5" stroke="currentColor" strokeWidth="1.5" />
      </svg>
    </div>
  )
}

function Metric({ label, value, tone }: { label: string; value: string; tone?: string }) {
  return (
    <div className="rounded-xl border border-steel-800 bg-steel-900/60 px-4 py-3">
      <p className="eyebrow">{label}</p>
      <p className={`mt-1 font-display text-2xl font-extrabold tabular-nums ${tone ?? ''}`}>{value}</p>
    </div>
  )
}
