import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useState, type ReactNode } from 'react'

import { api, ApiError, tokenStore } from '../api/client'
import { AuthContext } from './context'

export function AuthProvider({ children }: { children: ReactNode }) {
  const qc = useQueryClient()
  const [token, setToken] = useState(() => tokenStore.get())

  // Validates a stored token on page load.
  const { data: merchant, isPending } = useQuery({
    queryKey: ['merchant', token],
    queryFn: async () => {
      try {
        return await api.merchant(token ?? undefined)
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) {
          tokenStore.clear()
          setToken(null)
        }
        throw e
      }
    },
    enabled: !!token,
    retry: false,
    staleTime: Infinity,
  })

  const connect = useCallback(
    async (t: string) => {
      const m = await api.merchant(t) // throws ApiError on a bad token
      tokenStore.set(t)
      qc.setQueryData(['merchant', t], m)
      setToken(t)
    },
    [qc],
  )

  const disconnect = useCallback(() => {
    tokenStore.clear()
    setToken(null)
    qc.clear()
  }, [qc])

  return (
    <AuthContext.Provider
      value={{ merchant: token ? (merchant ?? null) : null, checking: !!token && isPending, connect, disconnect }}
    >
      {children}
    </AuthContext.Provider>
  )
}
