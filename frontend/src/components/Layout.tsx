import { useIsFetching } from '@tanstack/react-query'
import { NavLink, Outlet } from 'react-router-dom'

import { useAuth, useMerchant } from '../auth/context'

const NAV = [
  { to: '/', label: 'Board', hint: 'Live orders' },
  { to: '/products', label: 'Products', hint: 'Menu & stock' },
  { to: '/history', label: 'History', hint: 'All orders' },
  { to: '/events', label: 'Events', hint: 'Outbox & worker' },
  { to: '/simulator', label: 'Simulator', hint: 'Place test orders' },
]

export function Logo() {
  return (
    <div className="flex items-center gap-2.5">
      <svg viewBox="0 0 32 32" className="size-8" aria-hidden>
        <rect width="32" height="32" rx="8" fill="var(--color-steel-800)" />
        <path d="M8 7h16v15l-2 2-2-2-2 2-2-2-2 2-2-2-2 2-2-2z" fill="var(--color-paper)" />
        <rect x="11" y="11" width="10" height="2" rx="1" fill="var(--color-chili)" />
        <rect x="11" y="15" width="7" height="2" rx="1" fill="var(--color-ink)" opacity=".45" />
      </svg>
      <span className="font-display text-xl leading-none font-extrabold tracking-tight">
        the&nbsp;pass<span className="text-chili">.</span>
      </span>
    </div>
  )
}

function LiveIndicator() {
  const fetching = useIsFetching()
  return (
    <span className="flex items-center gap-2 font-mono text-[11px] tracking-widest text-steel-400 uppercase">
      <span className={`size-2 rounded-full bg-basil ${fetching ? 'animate-pulse-dot' : ''}`} />
      Live
    </span>
  )
}

export function Layout() {
  const merchant = useMerchant()
  const { disconnect } = useAuth()

  return (
    <div className="flex min-h-dvh flex-col">
      <header className="sticky top-0 z-40 border-b border-steel-800/80 bg-steel-950/85 backdrop-blur-md">
        <div className="mx-auto flex max-w-[1600px] flex-wrap items-center gap-x-8 gap-y-3 px-4 py-3 sm:px-6">
          <Logo />
          <nav className="order-last -mx-1 flex w-full gap-1 overflow-x-auto lg:order-none lg:w-auto lg:flex-1" aria-label="Main">
            {NAV.map((n) => (
              <NavLink
                key={n.to}
                to={n.to}
                end={n.to === '/'}
                title={n.hint}
                className={({ isActive }) =>
                  `relative shrink-0 rounded-lg px-3 py-1.5 text-sm font-medium transition ${
                    isActive ? 'bg-steel-800 text-steel-100' : 'text-steel-400 hover:text-steel-100'
                  }`
                }
              >
                {({ isActive }) => (
                  <>
                    {n.label}
                    {isActive && <span className="absolute inset-x-3 -bottom-[5px] h-0.5 rounded-full bg-chili" />}
                  </>
                )}
              </NavLink>
            ))}
          </nav>
          <div className="ml-auto flex items-center gap-4 lg:ml-0">
            <LiveIndicator />
            <div className="hidden text-right sm:block">
              <p className="text-sm leading-tight font-semibold">{merchant.name}</p>
              <p className="font-mono text-[10px] text-steel-500">{merchant.id.slice(0, 8)}…</p>
            </div>
            <button className="btn-ghost px-2.5 py-1.5 text-xs" onClick={disconnect}>
              Disconnect
            </button>
          </div>
        </div>
      </header>
      <main className="mx-auto w-full max-w-[1600px] flex-1 px-4 py-6 sm:px-6 sm:py-8">
        <Outlet />
      </main>
    </div>
  )
}

export function PageHeader({ eyebrow, title, children }: { eyebrow: string; title: string; children?: React.ReactNode }) {
  return (
    <div className="mb-6 flex flex-wrap items-end justify-between gap-4">
      <div>
        <p className="eyebrow">{eyebrow}</p>
        <h1 className="mt-1 font-display text-3xl font-extrabold tracking-tight sm:text-4xl">{title}</h1>
      </div>
      {children}
    </div>
  )
}
