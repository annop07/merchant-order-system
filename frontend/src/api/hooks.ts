import { useInfiniteQuery, useMutation, useQueries, useQuery, useQueryClient } from '@tanstack/react-query'

import { useToast } from '../components/toast-context'
import { api, ApiError } from './client'
import type { CreateProductInput, EventState, OrderAction, OrderStatus, UpdateProductInput } from './types'

// How often the board re-reads orders. The API has no push channel yet
// (WebSockets are an optional extra), so the dashboard polls.
export const BOARD_POLL_MS = 3000

export const keys = {
  orders: ['orders'] as const,
  ordersByStatus: (status: OrderStatus) => ['orders', 'status', status] as const,
  history: (status?: OrderStatus) => ['orders', 'history', status ?? 'ALL'] as const,
  stats: ['orders', 'stats'] as const,
  products: ['products'] as const,
  outbox: ['outbox'] as const,
}

export const BOARD_COLUMNS: OrderStatus[] = ['CREATED', 'ACCEPTED', 'PREPARING', 'READY']

// A board column shows at most this many tickets: the ones waiting longest.
export const BOARD_COLUMN_LIMIT = 100

/** One query per board column (oldest first), refreshed on an interval. */
export function useBoardOrders() {
  return useQueries({
    queries: BOARD_COLUMNS.map((status) => ({
      queryKey: keys.ordersByStatus(status),
      queryFn: () => api.listOrders({ status, limit: BOARD_COLUMN_LIMIT, sort: 'oldest' }),
      refetchInterval: BOARD_POLL_MS,
    })),
  })
}

export function useOrderHistory(status?: OrderStatus) {
  return useInfiniteQuery({
    queryKey: keys.history(status),
    queryFn: ({ pageParam }) => api.listOrders({ status, limit: 20, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_cursor,
    refetchInterval: BOARD_POLL_MS * 3,
  })
}

export function useOrderStats() {
  return useQuery({ queryKey: keys.stats, queryFn: api.orderStats, refetchInterval: BOARD_POLL_MS * 2 })
}

export function useProducts(poll = false) {
  return useQuery({
    queryKey: keys.products,
    queryFn: api.listProducts,
    refetchInterval: poll ? BOARD_POLL_MS : false,
  })
}

/** Shows API errors as toasts with the machine-readable code and request ID. */
function useErrorToast() {
  const toast = useToast()
  return (err: unknown) => {
    if (err instanceof ApiError) {
      toast.error(err.message, err.requestId ? `${err.code} · req ${err.requestId}` : err.code)
    } else {
      toast.error('Something went wrong.')
    }
  }
}

export function useTransition() {
  const qc = useQueryClient()
  const onError = useErrorToast()
  return useMutation({
    mutationFn: (v: { orderId: string; action: OrderAction; reason?: string }) =>
      api.transition(v.orderId, v.action, v.reason),
    onError,
    // Refresh everything an order transition can affect: columns, stats and stock.
    onSettled: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: keys.orders }),
        qc.invalidateQueries({ queryKey: keys.products }),
        qc.invalidateQueries({ queryKey: keys.outbox }),
      ]),
  })
}

export function useCreateProduct() {
  const qc = useQueryClient()
  const onError = useErrorToast()
  return useMutation({
    mutationFn: (input: CreateProductInput) => api.createProduct(input),
    onError,
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.products }),
  })
}

export function useUpdateProduct() {
  const qc = useQueryClient()
  const onError = useErrorToast()
  return useMutation({
    mutationFn: (v: { id: string; input: UpdateProductInput }) => api.updateProduct(v.id, v.input),
    onError,
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.products }),
  })
}

export function useAdjustStock() {
  const qc = useQueryClient()
  const onError = useErrorToast()
  return useMutation({
    mutationFn: (v: { id: string; delta: number; reason: string }) => api.adjustStock(v.id, v.delta, v.reason),
    onError,
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.products }),
  })
}

export function useOutboxStats() {
  return useQuery({ queryKey: [...keys.outbox, 'stats'], queryFn: api.outboxStats, refetchInterval: 2000 })
}

export function useOutboxEvents(state?: EventState) {
  return useQuery({
    queryKey: [...keys.outbox, 'events', state ?? 'all'],
    queryFn: () => api.outboxEvents(state),
    refetchInterval: 2000,
  })
}

export function useRetryEvent() {
  const qc = useQueryClient()
  const onError = useErrorToast()
  return useMutation({
    mutationFn: (id: string) => api.retryEvent(id),
    onError,
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.outbox }),
  })
}
