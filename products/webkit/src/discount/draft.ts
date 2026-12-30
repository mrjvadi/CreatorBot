import type { Discount, DiscountBody } from './api'

export type Draft = {
  code: string
  kind: 'percent' | 'amount'
  percent: number
  amount: number
  currency: string
  maxUses: number
  perUser: number
  minOrder: number
  expires: string
  enabled: boolean
}

export const emptyDraft = (currency: string): Draft => ({ code: '', kind: 'percent', percent: 10, amount: 0, currency, maxUses: 0, perUser: 1, minOrder: 0, expires: '', enabled: true })

export const fromDiscount = (d: Discount, expires: string, currency: string): Draft => ({
  code: d.code, kind: d.percent ? 'percent' : 'amount', percent: d.percent, amount: d.amount_minor, currency: d.currency || currency,
  maxUses: d.max_uses, perUser: d.per_user, minOrder: d.min_order_minor, expires, enabled: d.enabled,
})

/** A currency is sent only when an amount needs it: a plain percent code works in every one. */
export const body = (d: Draft, expires: string | null): DiscountBody => {
  const amount = d.kind === 'amount' ? d.amount : 0
  return {
    code: d.code.trim(), percent: d.kind === 'percent' ? d.percent : 0, amount_minor: amount,
    currency: amount > 0 || d.minOrder > 0 ? d.currency.trim() : '',
    max_uses: d.maxUses, per_user: d.perUser, min_order_minor: d.minOrder, expires_at: expires, enabled: d.enabled,
  }
}

/** Whether a code can be used now, and why not. */
export function discountState(d: Discount, now = Date.now()): { label: string; tone: string } {
  if (!d.enabled) return { label: 'Disabled', tone: 'off' }
  if (d.expires_at && new Date(d.expires_at).getTime() <= now) return { label: 'Expired', tone: 'off' }
  if (d.max_uses > 0 && d.used >= d.max_uses) return { label: 'Used up', tone: 'warn' }
  return { label: 'Active', tone: 'ok' }
}
