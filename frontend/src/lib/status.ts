import type { OrderAction, OrderStatus } from '../api/types'

export const STATUS_META: Record<OrderStatus, { label: string; dot: string; text: string }> = {
  CREATED: { label: 'New', dot: 'bg-chili', text: 'text-chili' },
  ACCEPTED: { label: 'Accepted', dot: 'bg-mustard', text: 'text-mustard' },
  PREPARING: { label: 'Cooking', dot: 'bg-ember', text: 'text-ember' },
  READY: { label: 'Ready', dot: 'bg-basil', text: 'text-basil' },
  COMPLETED: { label: 'Completed', dot: 'bg-steel-300', text: 'text-steel-300' },
  REJECTED: { label: 'Rejected', dot: 'bg-steel-600', text: 'text-steel-500' },
  CANCELLED: { label: 'Cancelled', dot: 'bg-steel-600', text: 'text-steel-500' },
}

export const ACTION_LABEL: Record<OrderAction, string> = {
  accept: 'Accept',
  reject: 'Reject',
  'start-preparation': 'Start cooking',
  'mark-ready': 'Mark ready',
  complete: 'Handed over',
  cancel: 'Cancel',
}

/** Actions that undo an order and need a reason. Everything else moves it forward. */
export const isDestructive = (a: OrderAction) => a === 'reject' || a === 'cancel'
