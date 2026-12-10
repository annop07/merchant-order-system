import { useCallback, useMemo, useRef, useState, type ReactNode } from 'react'

import { ToastContext, type Toast, type ToastApi, type Tone } from './toast-context'

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([])
  const nextId = useRef(1)

  const push = useCallback((tone: Tone, title: string, detail?: string) => {
    const id = nextId.current++
    setToasts((t) => [...t.slice(-3), { id, tone, title, detail }])
    setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), tone === 'error' ? 6000 : 3500)
  }, [])

  const api = useMemo<ToastApi>(
    () => ({ error: (t, d) => push('error', t, d), success: (t, d) => push('success', t, d) }),
    [push],
  )

  return (
    <ToastContext.Provider value={api}>
      {children}
      <div
        aria-live="polite"
        className="pointer-events-none fixed right-4 bottom-4 z-[60] flex w-[min(380px,calc(100vw-2rem))] flex-col gap-2"
      >
        {toasts.map((t) => (
          <div
            key={t.id}
            role={t.tone === 'error' ? 'alert' : 'status'}
            className={`pointer-events-auto animate-rise rounded-xl border px-4 py-3 shadow-2xl backdrop-blur ${
              t.tone === 'error' ? 'border-chili/40 bg-[#2a1511]/95' : 'border-basil/40 bg-[#14231a]/95'
            }`}
          >
            <div className="flex items-start gap-3">
              <span
                className={`mt-1.5 size-2 shrink-0 rounded-full ${t.tone === 'error' ? 'bg-chili' : 'bg-basil'}`}
              />
              <div className="min-w-0">
                <p className="text-sm font-semibold text-steel-100">{t.title}</p>
                {t.detail && <p className="mt-0.5 truncate font-mono text-[11px] text-steel-400">{t.detail}</p>}
              </div>
            </div>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  )
}
