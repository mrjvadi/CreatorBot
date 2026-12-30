import { useMemo, useState } from 'react'
import { Loader2, Receipt } from 'lucide-react'
import { api, type Purchase } from '../api'
import { useT } from '../i18n'
import { Link } from '../lib'
import { Badge, DataTable, DateText, EmptyState, ErrorState, LinkButton, MoneyText, PageHeader, SearchBox, Skeleton, StatusChip, type Column } from '../ui'
import { FilterChips, failureKey, monthLabel, useLive } from './customer'
import { useMedia } from '../lib'

const ACTIVE = ['requested', 'held', 'provisioning']
type Filter = 'all' | 'done' | 'failed' | 'running'
const group = (p: Purchase): Filter => (p.state === 'completed' ? 'done' : p.state === 'refused' || p.state === 'failed' ? 'failed' : 'running')

export function PurchasesPage() {
  const { t } = useT()
  const [list, reload] = useLive(() => api.purchases(), [], (d) => d.items.some((p) => ACTIVE.includes(p.state)), 5000)
  const [filter, setFilter] = useState<Filter>('all')
  const [q, setQ] = useState('')
  const wide = useMedia('(min-width: 960px)')

  const header = <PageHeader title={t('Purchases')} lead={t('Your purchase and renewal history.')} />
  if (list.state === 'loading')
    return (
      <>
        {header}
        <Skeleton.List rows={6} />
      </>
    )
  if (list.state === 'error')
    return (
      <>
        {header}
        <ErrorState title={t('The purchases could not be loaded')} error={list.error} onRetry={reload} />
      </>
    )
  const all = list.data.items
  if (all.length === 0)
    return (
      <>
        {header}
        <EmptyState icon={Receipt} title={t('You have not bought anything yet')} action={<LinkButton to="/new">{t('Create a bot')}</LinkButton>} />
      </>
    )
  const needle = q.trim().toLowerCase()
  const rows = all.filter((p) => (filter === 'all' || group(p) === filter) && (!needle || (p.title + ' ' + p.username).toLowerCase().includes(needle)))
  const total = all.filter((p) => p.state === 'completed' && !p.free)
  const sums = new Map<string, number>()
  for (const p of total) sums.set(p.price.asset, (sums.get(p.price.asset) ?? 0) + Number(p.price.minor))

  const toolbar = (
    <>
      <SearchBox value={q} onSearch={setQ} label={t('Search purchases')} placeholder={t('Search by bot name')} />
      <FilterChips
        label={t('Filter purchases')}
        value={filter}
        onChange={setFilter}
        items={[
          { id: 'all', label: t('All') },
          { id: 'done', label: t('Successful') },
          { id: 'failed', label: t('Failed') },
          { id: 'running', label: t('In progress') },
        ]}
      />
    </>
  )

  const grouped = !wide && rows.length > 10
  const months = grouped ? [...new Set(rows.map((p) => monthLabel(p.created_at)))] : []
  return (
    <>
      {header}
      <div className="pur-toolbar cloud-list-controls">{toolbar}</div>
      {grouped ? (
        months.map((m) => (
          <section key={m} className="pur-month">
            <h2>{m}</h2>
            <PurchaseList items={rows.filter((p) => monthLabel(p.created_at) === m)} showUser={false} />
          </section>
        ))
      ) : (
        <PurchaseList items={rows} showUser={false} empty={<p className="muted">{t('No purchases match this filter.')}</p>} />
      )}
      {wide && sums.size > 0 && (
        <p className="pur-total muted">
          {t('Total of successful purchases')}:{' '}
          {[...sums].map(([asset, minor]) => (
            <strong key={asset} className="pur-sum">
              <MoneyText minor={minor} asset={asset} />
            </strong>
          ))}
        </p>
      )}
    </>
  )
}

export function StateChip({ p }: { p: Purchase }) {
  const { t } = useT()
  switch (p.state) {
    case 'completed':
      return <StatusChip tone="ok">{t('Completed')}</StatusChip>
    case 'refused':
    case 'failed':
      return <StatusChip tone="danger">{t('Failed — refunded')}</StatusChip>
    default: {
      const Spin = ((x: Record<string, unknown>) => <Loader2 {...x} className="spin" />) as never
      return <StatusChip tone="warn" icon={Spin}>{t('In progress')}</StatusChip>
    }
  }
}

// PurchaseList is shared with the operator's purchases page (showUser).
export function PurchaseList({ items, showUser, empty }: { items: Purchase[]; showUser: boolean; empty?: React.ReactNode }) {
  const { t } = useT()
  const cols = useMemo<Column<Purchase>[]>(
    () => [
      { key: 'date', header: t('Date'), nowrap: true, hideOnCard: true, cell: (p) => <DateText iso={p.created_at} style="date" /> },
      {
        key: 'bot',
        header: t('Bot'),
        primary: true,
        cell: (p) => {
          const name = p.title || '@' + p.username
          return (
            <span className="pur-bot">
              {p.instance ? <Link to={`/bots/${encodeURIComponent(p.instance)}`}>{name}</Link> : name}
              <span className="mono muted small">@{p.username}</span>
            </span>
          )
        },
      },
      ...(showUser ? [{ key: 'user', header: t('User'), cell: (p: Purchase) => <span className="mono small">{p.user}</span> }] : []),
      {
        key: 'what',
        header: t('Description'),
        cell: (p) => (
          <span>
            {p.kind === 'renewal' ? t('Renewal') : t('New purchase')} · {p.plan_title}
          </span>
        ),
      },
      { key: 'when', header: t('Date'), hideOnCard: false, cell: (p) => <DateText iso={p.created_at} style="date" /> },
      { key: 'price', header: t('Amount'), align: 'end', cell: (p) => (p.free ? <Badge tone="neutral">{t('Free')}</Badge> : <strong><MoneyText minor={p.price.minor} asset={p.price.asset} /></strong>) },
      { key: 'state', header: t('Status'), status: true, cell: (p) => <StateChip p={p} /> },
    ],
    [t, showUser],
  )
  // the desktop table shows the date column first; the phone card shows it in line two
  const wide = useMedia('(min-width: 960px)')
  const columns = wide ? cols.filter((c) => c.key !== 'when') : cols.filter((c) => c.key !== 'date')
  return (
    <>
      <DataTable<Purchase> caption={t('Purchases')} columns={columns} rows={items} rowKey={(p) => p.id} empty={empty} />
      {items.some((p) => p.state === 'refused' || p.state === 'failed') && (
        <ul className="pur-fails">
          {items
            .filter((p) => p.state === 'refused' || p.state === 'failed')
            .map((p) => (
              <li key={p.id}>
                <p>
                  <strong>{p.title || '@' + p.username}</strong>: {t(failureKey(p.failure))}{' '}
                  {failureKey(p.failure) === 'Your balance is not enough.' && (
                    <>
                      <Link to="/wallet">{t('Top up your wallet')}</Link>
                      {' · '}
                    </>
                  )}
                  <Link to="/new">{t('Try again')}</Link>
                </p>
                {showUser && p.failure && (
                  <details>
                    <summary>{t('Technical details')}</summary>
                    <code>{p.failure}</code>
                  </details>
                )}
              </li>
            ))}
        </ul>
      )}
    </>
  )
}

