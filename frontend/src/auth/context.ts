import { createContext, useContext } from 'react'

import type { Merchant } from '../api/types'

export interface AuthState {
  merchant: Merchant | null
  checking: boolean
  connect: (token: string) => Promise<void>
  disconnect: () => void
}

export const AuthContext = createContext<AuthState | null>(null)

export function useAuth(): AuthState {
  const ctx = useContext(AuthContext)
  if (!ctx) throw new Error('useAuth must be used inside <AuthProvider>')
  return ctx
}

/** Like useAuth, but for pages that are only rendered once connected. */
export function useMerchant(): Merchant {
  const { merchant } = useAuth()
  if (!merchant) throw new Error('useMerchant used while disconnected')
  return merchant
}
