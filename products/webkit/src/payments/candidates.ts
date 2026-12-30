// The card payments a bank deposit may have paid.
import type { Payment } from './api'

/** Those it covers; the ones that asked exactly this sum first. */
export function candidates(amountRial: number, payments: Payment[]): Payment[] {
  const toman = Math.floor(amountRial / 10)
  return payments
    .filter((p) => p.currency === 'IRT' && p.price <= toman)
    .sort((a, b) => Number(b.asked === toman) - Number(a.asked === toman))
    .slice(0, 20)
}
