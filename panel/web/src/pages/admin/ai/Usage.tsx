import { useState } from 'react'
import { aiApi, type AICustomer, type AIUsage } from '../../../aiApi'
import { useT } from '../../../i18n'
import { Link, money, n } from '../../../lib'
import { Card, CardHeader, DataTable, EmptyState, ErrorState, Notice, Select, Skeleton, Stat, type Column } from '../../../ui'
import { NotRunning } from '../../ai/NotRunning'
import { useAILoad } from '../../ai/useAILoad'
import { usd } from './format'

const PERIODS = [1, 7, 30, 90]
const LIST_CAP = 200 // the hub asks for this many customers at most

export function UsageCard() {
  const { t } = useT()
  const [days, setDays] = useState(30)
  const [usage, reload] = useAILoad(() => aiApi.usage(days), [days])
  if (usage.state === 'off') return <NotRunning onRetry={reload} />
  const picker = (
    <Select aria-label={t('Period')} value={days} onChange={(e) => setDays(Number(e.target.value))}>
      {PERIODS.map((d) => <option key={d} value={d}>{d === 1 ? t('Today') : t('Last {n} days', { n: n(d) })}</option>)}
    </Select>
  )
  return (
    <Card as="section">
      <CardHeader title={t('Use by customer')} action={picker} />
      {usage.state === 'loading' && <Skeleton.List rows={4} />}
      {usage.state === 'error' && <ErrorState error={usage.error} onRetry={reload} />}
      {usage.state === 'ok' && <Totals usage={usage.data} />}
    </Card>
  )
}

function Totals({ usage }: { usage: AIUsage }) {
  const { t } = useT()
  const sum = (f: (c: AICustomer) => number) => usage.customers.reduce((a, c) => a + f(c), 0)
  const columns: Column<AICustomer>[] = [
    { key: 'payer', header: t('Customer'), primary: true, cell: (c) => <Link to={'/admin/users/' + c.payer.replace('user:', '')}><bdi dir="ltr" className="mono">{c.payer.replace('user:', '')}</bdi></Link> },
    { key: 'calls', header: t('Calls'), align: 'end', cell: (c) => n(c.calls) },
    { key: 'tokens', header: t('Tokens (in / out)'), align: 'end', cell: (c) => <bdi dir="ltr">{n(c.usage.input_tokens)} / {n(c.usage.output_tokens)}</bdi> },
    { key: 'income', header: t('Income'), align: 'end', cell: (c) => money(c.price_nano, 'TON') },
    { key: 'cost', header: t('Upstream cost ($)'), align: 'end', cell: (c) => usd(c.cost_nano_usd) },
  ]
  return (
    <>
      {usage.mismatches > 0 && (
        <Notice tone="error" title={t('{n} holds do not match the ledger', { n: n(usage.mismatches) })}>
          {t('What was taken from the wallet differs from the recorded use. Check the AI service before going on.')}
        </Notice>
      )}
      <div className="tiles ai-tiles">
        <Stat tone="blue" text label={t('Calls')} value={n(sum((c) => c.calls))} />
        <Stat tone="teal" label={t('Income')} text value={money(sum((c) => c.price_nano), 'TON')} />
        <Stat tone="violet" text label={t('Upstream cost ($)')} value={usd(sum((c) => c.cost_nano_usd))} />
        <Stat tone={usage.lost_nano_usd > 0 ? 'danger' : 'plain'} text label={t('Platform loss ($)')} value={usd(usage.lost_nano_usd)} note={t('{n} calls paid by the platform', { n: n(usage.lost_calls) })} />
      </div>
      {usage.customers.length >= LIST_CAP && <p className="hint">{t('Only the {n} largest customers are listed and totalled.', { n: n(LIST_CAP) })}</p>}
      <DataTable caption={t('Use by customer')} columns={columns} rows={usage.customers} rowKey={(c) => c.payer}
        empty={<EmptyState title={t('No use in this period')} />} />
    </>
  )
}
