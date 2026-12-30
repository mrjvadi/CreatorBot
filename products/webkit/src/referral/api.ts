// The /api/sales/referral wire types (products/kit/referral) and the calls on them.
import type { Call } from '../api'

export type Money = Record<string, number>
export type Referral = { enabled: boolean; percent: number }
export type ActiveReferral = Referral & { active: boolean }
export type Inviter = { inviter_id: number; username: string; invited: number; earned: Money | null }
export type ReferralTotals = { paid: Money; reversed: Money; items: Inviter[]; next: number | null }

export function createReferralApi(call: Call) {
  return {
    get: () => call<ActiveReferral>('GET', 'api/sales/referral'),
    save: (b: Referral) => call<ActiveReferral>('PUT', 'api/sales/referral', b),
    totals: (before: number | null) => call<ReferralTotals>('GET', 'api/sales/referral/totals' + (before ? `?before=${before}` : '')),
  }
}
export type ReferralApi = ReturnType<typeof createReferralApi>
