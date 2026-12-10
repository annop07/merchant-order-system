import type {
  CreateOrderInput,
  EventState,
  OutboxEvent,
  OutboxStats,
  CreateProductInput,
  Merchant,
  Order,
  OrderAction,
  OrderPage,
  OrderStats,
  OrderStatus,
  Product,
  UpdateProductInput,
} from './types'

/** An error response from the API, or a network failure (status 0). */
export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly details?: Record<string, string>
  readonly requestId?: string

  constructor(status: number, code: string, message: string, details?: Record<string, string>, requestId?: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.details = details
    this.requestId = requestId
  }
}

/** Turns a fetch Response into data or an ApiError, following the API's envelope contract. */
export async function parseResponse<T>(res: Response): Promise<{ body: T; headers: Headers; status: number }> {
  const text = await res.text()
  let json: unknown = undefined
  if (text) {
    try {
      json = JSON.parse(text)
    } catch {
      // Non-JSON body (e.g. a proxy error page): handled below.
    }
  }

  if (!res.ok) {
    const err = (json as { error?: { code?: string; message?: string; details?: Record<string, string>; request_id?: string } })
      ?.error
    throw new ApiError(
      res.status,
      err?.code ?? `HTTP_${res.status}`,
      err?.message ?? (res.status >= 500 ? 'The server is unavailable.' : res.statusText || 'Request failed.'),
      err?.details,
      err?.request_id ?? res.headers.get('X-Request-Id') ?? undefined,
    )
  }
  return { body: json as T, headers: res.headers, status: res.status }
}

const TOKEN_KEY = 'pass.merchantToken'

// sessionStorage: the token disappears when the tab closes. Fine for a demo
// dashboard; a production login would use short-lived JWTs (see ADR-008).
export const tokenStore = {
  get: () => sessionStorage.getItem(TOKEN_KEY),
  set: (t: string) => sessionStorage.setItem(TOKEN_KEY, t),
  clear: () => sessionStorage.removeItem(TOKEN_KEY),
}

interface RequestOptions {
  method?: string
  body?: unknown
  headers?: Record<string, string>
  auth?: boolean
  token?: string
}

async function request<T>(path: string, opts: RequestOptions = {}) {
  const headers: Record<string, string> = { Accept: 'application/json', ...opts.headers }
  if (opts.body !== undefined) headers['Content-Type'] = 'application/json'
  if (opts.auth !== false) {
    const token = opts.token ?? tokenStore.get()
    if (token) headers.Authorization = `Bearer ${token}`
  }

  let res: Response
  try {
    res = await fetch(path, {
      method: opts.method ?? 'GET',
      headers,
      body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
    })
  } catch {
    throw new ApiError(0, 'NETWORK_ERROR', 'Cannot reach the API. Is the backend running?')
  }
  return parseResponse<T>(res)
}

type Data<T> = { data: T }

export const api = {
  merchant: async (token?: string) => (await request<Data<Merchant>>('/api/v1/merchant', { token })).body.data,

  // Products
  listProducts: async () => (await request<Data<Product[]>>('/api/v1/products')).body.data,
  createProduct: async (input: CreateProductInput) =>
    (await request<Data<Product>>('/api/v1/products', { method: 'POST', body: input })).body.data,
  updateProduct: async (id: string, input: UpdateProductInput) =>
    (await request<Data<Product>>(`/api/v1/products/${id}`, { method: 'PATCH', body: input })).body.data,
  adjustStock: async (id: string, delta: number, reason: string) =>
    (
      await request<Data<Product>>(`/api/v1/products/${id}/stock-adjustments`, {
        method: 'POST',
        body: { delta, reason },
      })
    ).body.data,

  // Orders (merchant)
  listOrders: async (params: { status?: OrderStatus; limit?: number; cursor?: string; sort?: 'newest' | 'oldest' }) => {
    const q = new URLSearchParams()
    if (params.status) q.set('status', params.status)
    if (params.sort) q.set('sort', params.sort)
    if (params.limit) q.set('limit', String(params.limit))
    if (params.cursor) q.set('cursor', params.cursor)
    return (await request<OrderPage>(`/api/v1/orders?${q}`)).body
  },
  orderStats: async () => (await request<Data<OrderStats>>('/api/v1/orders/stats')).body.data,
  transition: async (id: string, action: OrderAction, reason?: string) =>
    (
      await request<Data<Order>>(`/api/v1/orders/${id}/${action}`, {
        method: 'POST',
        body: reason ? { reason } : undefined,
      })
    ).body.data,

  // Outbox (event pipeline)
  outboxStats: async () => (await request<Data<OutboxStats>>('/api/v1/outbox/stats')).body.data,
  outboxEvents: async (state?: EventState, limit = 60) => {
    const q = new URLSearchParams({ limit: String(limit) })
    if (state) q.set('state', state)
    return (await request<Data<OutboxEvent[]>>(`/api/v1/outbox/events?${q}`)).body.data
  },
  retryEvent: async (id: string) => {
    await request<void>(`/api/v1/outbox/events/${id}/retry`, { method: 'POST' })
  },

  // Orders (customer, public endpoint)
  placeOrder: async (input: CreateOrderInput, idempotencyKey: string) => {
    const res = await request<Data<Order>>('/api/v1/orders', {
      method: 'POST',
      body: input,
      auth: false,
      headers: { 'Idempotency-Key': idempotencyKey },
    })
    return {
      order: res.body.data,
      status: res.status,
      replayed: res.headers.get('Idempotent-Replayed') === 'true',
    }
  },
}
