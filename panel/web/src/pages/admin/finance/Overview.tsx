import { ArrowDownToLine, ArrowUpFromLine, Banknote, CreditCard, Inbox, Lock, TrendingUp, Wallet } from 'lucide-react'
import { financeApi } from '../../../financeApi'
import type { Money } from '../../../api'
import { useT } from '../../../i18n'
import { n, when } from '../../../lib'
import { ErrorState, MoneyText, Notice, PageHeader, Skeleton, Stat } from '../../../ui'
import { useLive } from '../shared'
import { PERIODS, usePeriod } from './shared'

const money = (m: Money) => <MoneyText minor={m.minor} asset={m.asset} />

export function FinanceOverviewPage() {
  const { t } = useT()
  const { range, picker } = usePeriod('30d')
  const q = useLive(() => financeApi.overview(range), [range], 60_000)
  const d = q.data
  const queue = (v: number | null) => (v === null ? t('Not available') : n(v))
  const bad = d && (d.ledger.drifted_accounts > 0 || d.ledger.unbalanced_assets > 0)
  const label = t(PERIODS.find((p) => p.id === range.period)!.label)
  return (
    <>
      <PageHeader title={t('Finance overview')} lead={t('All amounts are in TON.')} />
      {picker}
      {q.loading ? (
        <Skeleton.List rows={5} />
      ) : !d ? (
        <ErrorState error={q.error} onRetry={q.reload} />
      ) : (
        <div className="stack" aria-busy={q.refreshing || undefined}>
          {bad && (
            <Notice tone="error" title={t('The ledger does not add up')}>
              {t('{accounts} balances differ from their entries; {assets} assets do not sum to zero.', { accounts: n(d.ledger.drifted_accounts), assets: n(d.ledger.unbalanced_assets) })}
            </Notice>
          )}
          <section>
            <h2 className="fin-h">{t('In this period: {period}', { period: label })}</h2>
            <div className="fin-tiles">
              <Stat icon={TrendingUp} tone="teal" label={t('Platform revenue')} value={money(d.ledger.revenue)} />
              <Stat icon={ArrowDownToLine} label={t('Deposited from chain')} value={money(d.ledger.deposited)} />
              <Stat icon={CreditCard} tone="violet" label={t('Credited by hand or card')} value={money(d.ledger.manual_credit)} />
              <Stat icon={ArrowUpFromLine} tone="amber" label={t('Sent out of the platform')} value={money(d.ledger.withdrawn)} />
            </div>
            <dl className="fin-split">
              {([['Sales', d.ledger.revenue_sales], ['Ads revenue', d.ledger.revenue_ads], ['Withdrawal fees', d.ledger.revenue_fees], ['Other', d.ledger.revenue_other], ...(d.ledger.revenue_refunds?.minor ? [['Refunds', d.ledger.revenue_refunds] as const] : [])] as const).map(([k, v]) => (
                <div key={k}>
                  <dt>{t(k)}</dt>
                  <dd>{money(v)}</dd>
                </div>
              ))}
            </dl>
          </section>
          <section>
            <h2 className="fin-h">{t('Right now')}</h2>
            <div className="fin-tiles">
              <Stat icon={Wallet} label={t('Users’ balances')} value={money(d.ledger.user_balances)} />
              <Stat icon={Lock} tone="violet" label={t('Held for open orders')} value={money(d.ledger.held)} />
              <Stat icon={Banknote} tone="amber" to="/admin/withdrawals" label={t('Pending withdrawals')} value={money(d.ledger.pending_withdrawal_amount)} note={t('{n} requests, fee excluded', { n: n(d.ledger.pending_withdrawals) })} />
              <Stat icon={CreditCard} to="/admin/topups" label={t('Pending top-up requests')} value={queue(d.queues.topups)} />
              <Stat icon={Inbox} to="/admin/finance/deposits" label={t('Deposits not credited')} value={queue(d.queues.uncredited_deposits)} />
            </div>
          </section>
          {!bad && (
            <Notice tone="ok" title={t('The ledger checks passed')}>
              {t('Every balance matches its entries and every asset sums to zero.')} {t('As of {time}', { time: when(d.ledger.at, 'datetime') })}
            </Notice>
          )}
        </div>
      )}
    </>
  )
}
