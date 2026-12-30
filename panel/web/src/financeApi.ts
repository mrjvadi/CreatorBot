import { call, type Money, type Reconcile } from './api'

// The operator's finance pages (read only). Every total arrives computed by
// the service that owns the data; nothing here adds amounts.

export type Period = 'today' | '7d' | '30d' | 'all' | 'custom'
export type Range = { period: Period; from: string; to: string } // from/to: RFC 3339, custom only

export type FinanceOverview = {
  from?: string
  to?: string
  ledger: {
    at: string
    user_balances: Money
    held: Money
    deposited: Money
    manual_credit: Money
    withdrawn: Money
    revenue: Money
    revenue_sales: Money
    revenue_ads: Money
    revenue_fees: Money
    revenue_other: Money
    revenue_refunds?: Money
    pending_withdrawals: number
    pending_withdrawal_amount: Money
    drifted_accounts: number
    unbalanced_assets: number
  }
  queues: { topups: number | null; uncredited_deposits: number | null }
}

export type LedgerRow = { transaction_id: string; seq: number; reason: string; at: string; amount: Money; from: string[]; to: string[] }
export type Ledger = { items: LedgerRow[]; next_before?: number; count: number; sum: Money; reasons: string[] }
export type LedgerSide = { seq: number; account: string; type: string; amount: Money; balance_after: Money }
export type Refund = { transaction_id: string; amount: Money; actor: string; reason: string; at: string }
export type RefundState = { refundable: boolean; cap: Money; received: Money; refunded: Money; available: Money; items: Refund[] }
export type LedgerTx = { transaction_id: string; reason: string; reference: string; at: string; sides: LedgerSide[]; refund?: RefundState }
export type LedgerFilters = Range & { reason: string; user: string; min: string; max: string }
export type Reconciliations = { items: Reconcile[]; total: number; watching: boolean; in_transit: Money | null }

function params(o: Record<string, string | number>): string {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(o)) if (v !== '' && v !== 0) p.set(k, String(v))
  return p.toString()
}

export const financeApi = {
  overview: (r: Range) => call<FinanceOverview>('GET', `/api/admin/finance/overview?${params(r)}`),
  ledger: (f: LedgerFilters, before: number, limit: number) => call<Ledger>('GET', `/api/admin/finance/ledger?${params({ ...f, before, limit })}`),
  ledgerCsv: (f: LedgerFilters) => `/api/admin/finance/ledger.csv?${params(f)}`,
  tx: (id: string) => call<LedgerTx>('GET', `/api/admin/finance/ledger/${encodeURIComponent(id)}`),
  refund: (id: string, body: { amount_ton: string; reason: string; key: string }) => call('POST', `/api/admin/finance/ledger/${encodeURIComponent(id)}/refund`, body),
  reconciliations: (limit: number, offset: number) => call<Reconciliations>('GET', `/api/admin/finance/reconciliations?${params({ limit, offset })}`),
}
