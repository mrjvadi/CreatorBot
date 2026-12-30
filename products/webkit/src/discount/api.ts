// The /api/discounts wire types (products/kit/discount) and the calls on them.
import type { Call } from '../api'

export type Discount = {
  id: number
  code: string
  percent: number
  amount_minor: number
  currency: string
  max_uses: number
  per_user: number
  min_order_minor: number
  expires_at: string | null
  enabled: boolean
  used: number
  created_at: string
}
export type DiscountBody = Omit<Discount, 'id' | 'used' | 'created_at'>

export function createDiscountApi(call: Call) {
  return {
    list: () => call<{ items: Discount[] }>('GET', 'api/discounts').then((r) => r.items ?? []),
    save: (id: number | null, b: DiscountBody) =>
      call<{ discount: Discount }>(id ? 'PUT' : 'POST', id ? `api/discounts/${id}` : 'api/discounts', b).then((r) => r.discount),
    remove: (id: number) => call<{ ok: boolean }>('DELETE', `api/discounts/${id}`),
  }
}
export type DiscountApi = ReturnType<typeof createDiscountApi>
