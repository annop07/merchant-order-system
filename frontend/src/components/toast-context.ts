import { createContext, useContext } from 'react'

export type Tone = 'error' | 'success'
export interface Toast {
  id: number
  tone: Tone
  title: string
  detail?: string
}

export interface ToastApi {
  error: (title: string, detail?: string) => void
  success: (title: string, detail?: string) => void
}

export const ToastContext = createContext<ToastApi | null>(null)

export function useToast(): ToastApi {
  const ctx = useContext(ToastContext)
  if (!ctx) throw new Error('useToast must be used inside <ToastProvider>')
  return ctx
}
