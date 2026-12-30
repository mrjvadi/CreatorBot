import { useMemo } from 'react'
import type { Period, Range } from '../../../financeApi'
import { Moment } from '../../../components/Moment'
import { useT } from '../../../i18n'
import { fromLocalInput, toLocalInput } from '../../../lib'
import { FilterChips, useHashQuery } from '../shared'
import '../../../styles/pages/finance.css'

export const PERIODS: { id: Period; label: string }[] = [
  { id: 'today', label: 'Today' },
  { id: '7d', label: 'Last 7 days' },
  { id: '30d', label: 'Last 30 days' },
  { id: 'all', label: 'All time' },
  { id: 'custom', label: 'Chosen range' },
]

const weekAgo = () => new Date(Date.now() - 7 * 86400e3)
const now = () => new Date()

// usePeriod keeps the chosen period in the address.
export function usePeriod(fallback: Period): { range: Range; picker: React.ReactNode } {
  const { t } = useT()
  const [qs, setQs] = useHashQuery()
  const p = qs.get('period')
  const period = PERIODS.some((x) => x.id === p) ? (p as Period) : fallback
  const custom = period === 'custom'
  const from = custom ? (qs.get('from') ?? '') : ''
  const to = custom ? (qs.get('to') ?? '') : ''
  const range = useMemo(() => ({ period, from, to }), [period, from, to])
  const moment = (key: 'from' | 'to', label: string, empty: string, suggest: () => Date) => (
    <Moment
      label={t(label)}
      empty={t(empty)}
      suggest={suggest}
      value={toLocalInput(range[key] || null)}
      onChange={(v) => setQs({ [key]: fromLocalInput(v), before: null }, true)}
    />
  )
  const picker = (
    <div className="fin-period">
      <FilterChips label={t('Period')} value={period} onChange={(id) => setQs({ period: id === fallback ? null : id, from: null, to: null, before: null })} items={PERIODS.map((x) => ({ id: x.id, label: t(x.label) }))} />
      {custom && (
        <div className="fin-range">
          {moment('from', 'From date', 'From the beginning', weekAgo)}
          {moment('to', 'To date', 'Until now', now)}
        </div>
      )}
    </div>
  )
  return { range, picker }
}

// What the ledger's reason codes mean. An unknown code is shown as it is.
const REASONS: Record<string, string> = {
  'hold.place': 'Order hold',
  'hold.capture': 'Purchase taken',
  'hold.release': 'Hold returned',
  'withdraw.hold': 'Withdrawal requested',
  'withdraw.release': 'Withdrawal returned',
  'withdraw.sent': 'Withdrawal sent',
  p2p: 'Transfer between users',
  manual_credit: 'Manual credit',
  'credit.grant': 'Manual credit',
  topup: 'Wallet top-up',
  ads_payout: 'Publisher payout',
  ads_fee: 'Ads fee',
  ads_budget: 'Ads budget',
  ads_refund: 'Ads refund',
  'admin.refund': 'Refund',
}

export function useReason(): (code: string) => string {
  const { t } = useT()
  return (code) => (REASONS[code] ? t(REASONS[code]) : code)
}

// useAccount names a ledger account id ("user:5:TON") for a person.
export function useAccount(): (id: string) => string {
  const { t } = useT()
  return (id) => {
    const [kind, who] = id.split(':')
    if (kind === 'user' && who) return t('User {id}', { id: who })
    if (kind === 'hold' && who) return t('Held for user {id}', { id: who })
    if (kind === 'system' && who === 'revenue') return t('Platform revenue account')
    if (kind === 'system' && who === 'treasury') return t('Treasury')
    if (kind === 'system' && who === 'ads') return t('Ads account')
    if (id === 'chain:ton') return t('TON network')
    return id
  }
}
