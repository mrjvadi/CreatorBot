import { useEffect } from 'react'
import { Download, Receipt } from 'lucide-react'
import { adminLists, api, type Purchase, type PurchaseState } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { Badge, Button, DataTable, DateText, EmptyState, ErrorState, MoneyText, PageHeader, Pagination, SearchBox, Skeleton, StatusChip, type Column, type Tone } from '../../ui'
import { FilterChips, useHashQuery, useLive, UserId, lastPage, usePageSize } from './shared'
import { downloadCsv, tonOf } from './moneyCsv'
import '../../styles/pages/admin.css'
import '../../styles/pages/admin-money.css'

const STATES: Record<PurchaseState, { tone: Tone; label: string }> = {
  completed: { tone: 'ok', label: 'Completed' },
  failed: { tone: 'danger', label: 'Failed — refunded' },
  refused: { tone: 'danger', label: 'Failed — refunded' },
  provisioning: { tone: 'warn', label: 'Provisioning' },
  requested: { tone: 'warn', label: 'Requested' },
  held: { tone: 'warn', label: 'Held' },
}

export function AdminPurchasesPage() {
  const { t, tn } = useT()
  const [qs, setQs] = useHashQuery()
  const q = qs.get('q') ?? ''
  const st = qs.get('status') ?? ''
  const status = (STATES as Record<string, unknown>)[st] ? st : ''
  const pageSize = usePageSize()
  const page = Math.max(1, Number(qs.get('page')) || 1)
  const list = useLive(() => adminLists.purchases({ q, status, limit: pageSize, offset: (page - 1) * pageSize }), [q, status, page, pageSize])
  const stats = useLive(() => api.admin.stats(), [])

  useEffect(() => {
    if (list.data && list.data.items.length === 0 && page > 1) {
      const last = lastPage(list.data.total ?? 0, pageSize)
      setQs({ page: last > 1 ? String(last) : null }, true)
    }
  }, [list.data, page, pageSize, setQs])

  const total = list.data?.total ?? 0
  const filtered = q !== '' || status !== ''
  const clear = () => setQs({ q: null, status: null, page: null })
  const chips = [
    { id: '', label: t('All') },
    { id: 'completed', label: t('Successful') },
    { id: 'failed', label: t('Failed') },
    { id: 'refused', label: t('Refused') },
    { id: 'provisioning', label: t('In progress') },
    { id: 'requested', label: t('Requested') },
    { id: 'held', label: t('Held') },
  ]

  const columns: Column<Purchase>[] = [
    {
      key: 'what',
      header: t('Purchase'),
      primary: true,
      cell: (p) => (
        <span className="cell-bot">
          <span>{p.title || '@' + p.username}</span>
          <span className="muted small">
            {p.kind === 'renewal' ? t('Renewal') : t('New purchase')} · {p.plan_title}
          </span>
          <Failure p={p} />
        </span>
      ),
    },
    { key: 'state', header: t('Status'), status: true, cell: (p) => <PurchaseChip p={p} /> },
    { key: 'user', header: t('User'), cell: (p) => <UserId id={p.user} /> },
    { key: 'price', header: t('Amount'), align: 'end', cell: (p) => (p.free ? <Badge tone="neutral">{t('Free')}</Badge> : <MoneyText minor={p.price.minor} asset={p.price.asset} />) },
    { key: 'date', header: t('Date'), cell: (p) => <DateText iso={p.created_at} /> },
  ]

  const exportCsv = () =>
    downloadCsv(
      'purchases',
      [t('Purchase'), t('Status'), t('User'), t('Amount'), 'asset', t('Date')],
      (list.data?.items ?? []).map((p) => [`${p.title || '@' + p.username} · ${p.plan_title}`, t(STATES[p.state]?.label ?? p.state), p.user, p.free ? 0 : tonOf(p.price.minor), p.price.asset, p.created_at]),
    )
  const head = (
    <PageHeader
      title={t('Users’ purchases')}
      lead={stats.data ? t('Today {a} · 7 days {b}', { a: n(stats.data.purchases_today), b: n(stats.data.purchases_7d) }) : t('Purchases and renewals of all users.')}
      action={
        <Button variant="secondary" icon={Download} disabled={!list.data || list.data.items.length === 0} onClick={exportCsv}>
          {t('Export CSV')}
        </Button>
      }
    />
  )
  return (
    <>
      {head}
      <div className={'admin-list' + (list.refreshing ? ' is-refreshing' : '')} aria-busy={list.refreshing || undefined}>
        {list.loading ? (
          <Skeleton.List rows={8} />
        ) : list.error || !list.data ? (
          <ErrorState error={list.error} onRetry={list.reload} />
        ) : (
          <DataTable
            caption={t('Users’ purchases')}
            rows={list.data.items}
            rowKey={(p) => p.id}
            columns={columns}
            rowClass={(p) => (p.state === 'failed' || p.state === 'refused' ? 'row-bad' : undefined)}
            toolbar={
              <>
                <SearchBox value={q} onSearch={(v) => setQs({ q: v || null, page: null }, true)} label={t('Search purchases')} placeholder={t('User id, bot or purchase id')} />
                <FilterChips label={t('Filter by status')} items={chips} value={status} onChange={(id) => setQs({ status: id || null, page: null })} />
                <span className="toolbar-count muted small" role="status" aria-live="polite">
                  {tn('{n} purchase', '{n} purchases', total, { n: n(total) })}
                </span>
              </>
            }
            empty={
              filtered ? (
                <EmptyState icon={Receipt} title={t('No results')} action={<Button variant="secondary" onClick={clear}>{t('Clear filters')}</Button>}>
                  {t('Nothing matches your search. Clear it to see everything.')}
                </EmptyState>
              ) : (
                <EmptyState icon={Receipt} title={t('No purchases yet.')} />
              )
            }
            footer={<Pagination page={page} pageSize={pageSize} total={total} onPage={(p) => setQs({ page: p > 1 ? String(p) : null })} />}
          />
        )}
      </div>
    </>
  )
}

function PurchaseChip({ p }: { p: Purchase }) {
  const { t } = useT()
  const x = STATES[p.state] ?? { tone: 'neutral' as Tone, label: p.state }
  return <StatusChip tone={x.tone}>{t(x.label)}</StatusChip>
}

// Failed and refused purchases say what happened in words, with the raw code
// one click away for the operator who needs it.
function Failure({ p }: { p: Purchase }) {
  const { t } = useT()
  if (p.state !== 'failed' && p.state !== 'refused') return null
  return (
    <div className="failure">
      <span>{p.state === 'refused' ? t('The purchase was refused.') : t('The purchase did not go through.')}</span>
      {p.failure && (
        <details>
          <summary>{t('Technical details')}</summary>
          <code className="ltr" dir="ltr">{p.failure}</code>
        </details>
      )}
    </div>
  )
}
