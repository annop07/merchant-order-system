// Types mirror the Go API (docs/api/openapi.yaml). Money is always integer satang.

export const ORDER_STATUSES = [
  'CREATED',
  'ACCEPTED',
  'PREPARING',
  'READY',
  'COMPLETED',
  'REJECTED',
  'CANCELLED',
] as const
export type OrderStatus = (typeof ORDER_STATUSES)[number]

export type OrderAction = 'accept' | 'reject' | 'start-preparation' | 'mark-ready' | 'complete' | 'cancel'

export interface OrderItem {
  product_id: string
  product_name: string
  unit_price_satang: number
  quantity: number
  line_total_satang: number
}

export interface Order {
  id: string
  order_number: number
  status: OrderStatus
  customer_name: string
  note: string
  subtotal_satang: number
  status_reason?: string
  items: OrderItem[]
  allowed_actions: OrderAction[]
  created_at: string
  updated_at: string
  completed_at?: string
}

export interface OrderPage {
  data: Order[]
  next_cursor?: string
}

export interface OrderStats {
  count_by_status: Record<OrderStatus, number>
  completed_revenue_satang: number
}

export interface Product {
  id: string
  sku: string
  name: string
  price_satang: number
  on_hand_qty: number
  reserved_qty: number
  available_qty: number
  is_active: boolean
  created_at: string
  updated_at: string
}

export interface Merchant {
  id: string
  name: string
}

export interface CreateProductInput {
  sku: string
  name: string
  price_satang: number
  initial_stock: number
}

export interface UpdateProductInput {
  name?: string
  price_satang?: number
  is_active?: boolean
}

export interface CreateOrderInput {
  merchant_id: string
  customer_name: string
  note?: string
  items: { product_id: string; quantity: number }[]
}

export type EventState = 'pending' | 'retrying' | 'published' | 'dead_lettered'

export interface OutboxStats {
  pending: number
  retrying: number
  published: number
  dead_lettered: number
  oldest_pending_age_seconds?: number
  lag_p50_ms?: number
  lag_p95_ms?: number
  duplicates_absorbed: number
}

export interface OutboxEvent {
  id: string
  sequence_no: number
  aggregate_id: string
  order_number: number
  event_type: string
  state: EventState
  attempts: number
  last_error?: string
  occurred_at: string
  next_attempt_at: string
  published_at?: string
  failed_at?: string
  payload: unknown
}
