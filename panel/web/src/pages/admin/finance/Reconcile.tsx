import { useState } from 'react'
import { Scale } from 'lucide-react'
import type { Reconcile, ReconcileStatus } from '../../../api'
import { financeApi } from '../../../financeApi'
import { useT } from '../../../i18n'
import { DataTable, DateText, EmptyState, ErrorState, MoneyText, PageHeader, Pagination, Skeleton, StatusChip, type Column, type Tone } from '../../../ui'
import { ReconcileCard } from '../Deposits'
import { useLive, usePageSize } from '../shared'
import '../../../styles/pages/admin-money.css'
import '../../../styles/pages/finance.css'

const STATUS: Record<ReconcileStatus, [Tone, string]> = {
  ok: ['ok', 'Agrees'],
  shortfall: ['danger', 'Short'],
  surplus: ['warn', 'Surplus'],
  lagging: ['info', 'Catching up'],
  error: ['warn', 'Failed'],
}

export function FinanceReconcilePage() {
  const { t } = useT()
  const size = usePageSize()
  const [page, setPage] = useState(1)
  const q = useLive(() => financeApi.reconciliations(size, (page - 1) * size), [size, page], 60_000)
  const latest = useLive(() => financeApi.reconciliations(1, 0), [], 60_000)
  const ton = (v: number) => <MoneyText minor={v} asset="TON" />
  const columns: Column<Reconcile>[] = [
    { key: 'at', header: t('Checked at'), primary: true, nowrap: true, cell: (r) => <DateText iso={r.at} style="datetime" /> },
    { key: 'status', header: t('Result'), status: true, cell: (r) => <span title={r.detail}><StatusChip tone={STATUS[r.status][0]}>{t(STATUS[r.status][1])}</StatusChip></span> },
    { key: 'chain', header: t('On chain'), nowrap: true, cell: (r) => ton(r.on_chain) },
    { key: 'credited', header: t('Credited'), nowrap: true, cell: (r) => ton(r.credited) },
    { key: 'unmatched', header: t('Unmatched'), nowrap: true, cell: (r) => ton(r.unmatched) },
    { key: 'diff', header: t('Difference'), nowrap: true, cell: (r) => ton(r.difference) },
  ]
  return (
    <>
      <PageHeader title={t('Reconciliation')} lead={t('Each run compares the deposit address on chain with what the ledger took from it, plus deposits not credited yet. Payouts in transit are allowed for.')} />
      {latest.data && <ReconcileCard r={latest.data.items[0]} watching={latest.data.watching} loading={false} />}
      {latest.data?.in_transit && (
        <p className="fin-transit">
          <span>{t('Payouts in transit now')}</span> <MoneyText minor={latest.data.in_transit.minor} asset={latest.data.in_transit.asset} />
        </p>
      )}
      {q.loading ? (
        <Skeleton.List rows={5} />
      ) : !q.data ? (
        <ErrorState error={q.error} onRetry={q.reload} />
      ) : (
        <div className="admin-list" aria-busy={q.refreshing || undefined}>
          <DataTable
            caption={t('Past checks')}
            rows={q.data.items}
            rowKey={(r) => r.at}
            columns={columns}
            empty={<EmptyState icon={Scale} title={t('No check has run yet.')} />}
            footer={<Pagination page={page} pageSize={size} total={q.data.total} onPage={setPage} />}
          />
        </div>
      )}
    </>
  )
}
