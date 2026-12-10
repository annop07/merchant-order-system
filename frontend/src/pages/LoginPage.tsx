import { useState, type FormEvent } from 'react'

import { ApiError } from '../api/client'
import { useAuth } from '../auth/context'
import { Logo } from '../components/Layout'

export function LoginPage() {
  const { connect } = useAuth()
  const [token, setToken] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError(null)
    try {
      await connect(token.trim())
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Could not connect.')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="grid min-h-dvh place-items-center px-4">
      <div className="w-full max-w-sm animate-rise">
        <Logo />
        <h1 className="mt-8 font-display text-4xl leading-[1.05] font-extrabold tracking-tight">
          Every order,
          <br />
          <span className="text-chili">exactly once.</span>
        </h1>
        <p className="mt-3 text-sm text-steel-400">
          Merchant dashboard for the Order Reliability System. Connect with your merchant API token.
        </p>

        <form onSubmit={submit} className="panel mt-8 p-5">
          <label htmlFor="token" className="label">
            Merchant API token
          </label>
          <input
            id="token"
            type="password"
            autoComplete="off"
            className="field font-mono"
            value={token}
            onChange={(e) => setToken(e.target.value)}
            placeholder="••••••••••••"
            autoFocus
          />
          {error && (
            <p role="alert" className="mt-2 text-sm text-chili">
              {error}
            </p>
          )}
          <button className="btn-primary mt-4 w-full py-2.5" disabled={busy || !token.trim()}>
            {busy ? 'Connecting…' : 'Open the pass'}
          </button>
          {import.meta.env.DEV && (
            <p className="mt-4 border-t border-steel-800 pt-3 text-xs text-steel-500">
              Local dev: the API seeds a demo merchant with the token{' '}
              <code className="rounded bg-steel-800 px-1 py-0.5 font-mono text-steel-300">dev-merchant-token</code>{' '}
              (see <code className="font-mono">docker-compose.yml</code>).
            </p>
          )}
        </form>
      </div>
    </div>
  )
}
