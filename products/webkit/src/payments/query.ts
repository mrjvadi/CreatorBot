// Which lists a filter of the payments page reads.
import type { PaymentQuery } from './api'

export type Filter = 'attention' | 'review' | 'held' | 'paid' | 'failed' | 'waiting' | 'all'
export type Search = { by: 'code' | 'user'; text: string }

export const FILTERS: { key: Filter; label: string }[] = [
  { key: 'attention', label: 'Needs you' },
  { key: 'held', label: 'Held' },
  { key: 'review', label: 'Receipts' },
  { key: 'paid', label: 'Money received' },
  { key: 'failed', label: 'Unpaid' },
  { key: 'waiting', label: 'Not paid yet' },
  { key: 'all', label: 'All' },
]

/** A search looks everywhere; «needs you» reads the held ones first, then the receipts. */
export function queries(filter: Filter, search: Search): PaymentQuery[] {
  const text = search.text.trim()
  if (text) return [search.by === 'code' ? { code: text } : { user_id: text }]
  if (filter === 'attention') return [{ tab: 'held' }, { tab: 'review' }]
  return [{ tab: filter === 'all' ? '' : filter }]
}
