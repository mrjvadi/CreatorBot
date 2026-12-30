import type { StatementEntry } from './api'

// Every ledger reason the wallet can post, worded as the wallet bot words it.
// Shared by the customer wallet and the operator's user page.
export const REASON_LABEL: Record<string, string> = {
  topup: 'Wallet top-up',
  manual_credit: 'Manual balance credit',
  'hold.place': 'Bot purchase reserved',
  'hold.capture': 'Bot purchase',
  purchase: 'Bot purchase',
  'hold.release': 'Purchase refunded',
  'withdraw.hold': 'Withdrawal requested',
  'withdraw.release': 'Withdrawal returned',
  'withdraw.sent': 'Withdrawal sent',
  'credit.grant': 'Gift credit',
  payment: 'Payment',
  ads_budget: 'Campaign budget',
  ads_refund: 'Campaign budget refunded',
  ads_payout: 'Ads earnings',
  deposit: 'Wallet top-up',
  'creator.refund': 'Purchase refunded',
  refund: 'Purchase refunded',
  renewal: 'Bot renewal',
}

export function entryLabel(e: StatementEntry, t: (k: string) => string): string {
  const out = e.amount.minor.startsWith('-')
  if (e.reason === 'p2p') return t(out ? 'To another user' : 'From another user')
  if (REASON_LABEL[e.reason]) return t(REASON_LABEL[e.reason]!)
  // A reason already written in words (not a machine code) is shown as it is.
  if (/[؀-ۿ]/.test(e.reason)) return e.reason
  return t(out ? 'Spent' : 'Received')
}
