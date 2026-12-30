import { latinDigits, searchKey } from '../lib-search'
import { useMemo, useState } from 'react'
import { ArrowDown, ArrowUp, ArrowUpDown, CheckCircle2, Download, Loader2, Receipt, TriangleAlert } from 'lucide-react'
import { api, type Purchase } from '../api'
import { useT } from '../i18n'
import { Link, n, useMedia } from '../lib'
import { Badge, Button, DataTable, DateText, EmptyState, ErrorState, LinkButton, MoneyText, PageHeader, SearchBox, Skeleton, Stat, StatusChip, type Column } from '../ui'
import { FilterChips, failureKey, plainAmount, useLive } from './customer'

const ACTIVE = ['requested', 'held', 'provisioning']
type Filter = 'all' | 'done' | 'failed' | 'running'
type SortKey = 'date' | 'bot' | 'amount' | 'status'
const group = (p: Purchase): Filter => (p.state === 'completed' ? 'done' : p.state === 'refused' || p.state === 'failed' ? 'failed' : 'running')
const name = (p: Purchase) => p.title || '@' + p.username

export function PurchasesPage() {
  const { t } = useT()
  const [list, reload] = useLive(() => api.purchases(), [], (d) => d.items.some((p) => ACTIVE.includes(p.state)), 5000)
  const [filter, setFilter] = useState<Filter>('all')
  const [q, setQ] = useState('')
  const [sort, setSort] = useState<{ key: SortKey; dir: 'asc' | 'desc' }>({ key: 'date', dir: 'desc' })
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
  const needle = searchKey(q)
  const matched = all.filter((p) => (filter === 'all' || group(p) === filter) && (!needle || [p.title, p.username, p.plan_title].some(v => searchKey(v).includes(needle))))
  const dirN = sort.dir === 'asc' ? 1 : -1
  const rows = [...matched].sort((a, b) => {
    switch (sort.key) {
      case 'bot': return name(a).localeCompare(name(b)) * dirN
      case 'amount': return (Number(a.price.minor) - Number(b.price.minor)) * dirN
      case 'status': return (group(a) < group(b) ? -1 : group(a) > group(b) ? 1 : 0) * dirN
      default: return (+new Date(a.created_at) - +new Date(b.created_at)) * dirN
    }
  })
  const total = all.filter((p) => p.state === 'completed' && !p.free)
  const sums = new Map<string, number>()
  for (const p of total) sums.set(p.price.asset, (sums.get(p.price.asset) ?? 0) + Number(p.price.minor))
  const shown = new Map<string, number>()
  for (const p of rows) if (p.state === 'completed' && !p.free) shown.set(p.price.asset, (shown.get(p.price.asset) ?? 0) + Number(p.price.minor))
  const count = (f: Filter) => (f === 'all' ? all.length : all.filter((p) => group(p) === f).length)

  function exportCsv() {
    const cell = (v: string) => '"' + (/^[=+@]/.test(v) ? "'" + v : v).replace(/"/g, '""') + '"'
    const lines = [[t('Date'), t('Bot'), t('Description'), t('Amount'), t('Asset'), t('Status')].map(cell).join(',')]
    for (const p of rows) {
      const status = p.state === 'completed' ? t('Completed') : group(p) === 'failed' ? t('Failed — refunded') : t('In progress')
      lines.push([new Date(p.created_at).toISOString(), name(p) + ' @' + p.username, (p.kind === 'renewal' ? t('Renewal') : t('New purchase')) + ' · ' + p.plan_title, p.free ? t('Free') : plainAmount(p.price.minor), p.free ? '' : p.price.asset, status].map(cell).join(','))
    }
    const url = URL.createObjectURL(new Blob(['\ufeff' + lines.join('\r\n')], { type: 'text/csv;charset=utf-8' }))
    const a = document.createElement('a')
    a.href = url
    a.download = 'purchases.csv'
    document.body.appendChild(a)
    a.click()
    a.remove()
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  }

  const th = (key: SortKey, label: string, end?: boolean) => (
    <th scope="col" className={end ? 'num' : undefined} aria-sort={sort.key === key ? (sort.dir === 'asc' ? 'ascending' : 'descending') : 'none'}>
      <button type="button" className="pur-sort" onClick={() => setSort({ key, dir: sort.key === key && sort.dir === 'desc' ? 'asc' : 'desc' })}>
        {label}
        {sort.key === key ? sort.dir === 'asc' ? <ArrowUp aria-hidden /> : <ArrowDown aria-hidden /> : <ArrowUpDown aria-hidden className="idle" />}
      </button>
    </th>
  )
  const totalText = (m: Map<string, number>) => [...m].map(([asset, minor]) => <strong key={asset} className="pur-sum"><MoneyText minor={minor} asset={asset} /></strong>)

  return (
    <div className="pur">
      {header}
      <section className="tiles pur-kpis" aria-label={t('Status')}>
        <Stat icon={Receipt} tone="violet" label={t('Total of successful purchases')} value={sums.size > 0 ? <span className="pur-kpi-sums">{totalText(sums)}</span> : '—'} note={t('{n} purchases', { n: n(total.length) })} />
        <Stat icon={CheckCircle2} tone="teal" label={t('Successful')} value={n(count('done'))} />
        <Stat icon={Loader2} tone="amber" label={t('In progress')} value={n(count('running'))} />
        <Stat icon={TriangleAlert} tone={count('failed') > 0 ? 'danger' : 'plain'} label={t('Failed')} value={n(count('failed'))} />
      </section>
      <section className="card pad-0">
        <div className="toolbar pur-toolbar">
          <SearchBox value={q} onSearch={setQ} label={t('Search purchases')} placeholder={t('Search by bot name')} />
          <FilterChips
            label={t('Filter purchases')}
            value={filter}
            onChange={setFilter}
            items={[
              { id: 'all', label: <>{t('All')} <span className="count">{n(count('all'))}</span></> },
              { id: 'done', label: <>{t('Successful')} <span className="count">{n(count('done'))}</span></> },
              { id: 'failed', label: <>{t('Failed')} <span className="count">{n(count('failed'))}</span></> },
              { id: 'running', label: <>{t('In progress')} <span className="count">{n(count('running'))}</span></> },
            ]}
          />
          <Button variant="ghost" size="sm" icon={Download} className="pur-export" disabled={rows.length === 0} onClick={exportCsv}>{t('Export CSV')}</Button>
        </div>
        {rows.length === 0 ? (
          <div className="pur-none">
            <p role="status">{t('No purchases match this filter.')}</p>
            <Button variant="secondary" onClick={() => { setQ(''); setFilter('all') }}>{t('Clear filters')}</Button>
          </div>
        ) : wide ? (
          <table className="dt">
            <caption className="sr">{t('Purchases')}</caption>
            <thead>
              <tr>
                {th('date', t('Date'))}
                {th('bot', t('Bot'))}
                <th scope="col">{t('Description')}</th>
                {th('amount', t('Amount'), true)}
                {th('status', t('Status'))}
              </tr>
            </thead>
            <tbody>
              {rows.map((p) => (
                <tr key={p.id}>
                  <td className="nowrap"><DateText iso={p.created_at} style="date" /></td>
                  <td><BotCell p={p} /></td>
                  <td>{p.kind === 'renewal' ? t('Renewal') : t('New purchase')} · {latinDigits(p.plan_title ?? '')}</td>
                  <td className="num">{p.free ? <Badge tone="neutral">{t('Free')}</Badge> : <strong><MoneyText minor={p.price.minor} asset={p.price.asset} /></strong>}</td>
                  <td><StateChip p={p} /></td>
                </tr>
              ))}
            </tbody>
            {shown.size > 0 && (
              <tfoot>
                <tr>
                  <td colSpan={3}>{t('Total of successful purchases')}</td>
                  <td className="num">{totalText(shown)}</td>
                  <td />
                </tr>
              </tfoot>
            )}
          </table>
        ) : (
          <PurchaseCards items={rows} />
        )}
        <FailNotes items={rows} showUser={false} />
      </section>
    </div>
  )
}

function BotCell({ p }: { p: Purchase }) {
  return (
    <span className="pur-bot">
      {p.instance ? <Link to={`/bots/${encodeURIComponent(p.instance)}`}>{name(p)}</Link> : name(p)}
      <span className="mono muted small">@{p.username}</span>
    </span>
  )
}

function PurchaseCards({ items }: { items: Purchase[] }) {
  const { t } = useT()
  return (
    <ul className="pur-cards" aria-label={t('Purchases')}>
      {items.map((p) => (
        <li key={p.id} className="pur-card">
          <div className="pur-card-top">
            <BotCell p={p} />
            <StateChip p={p} />
          </div>
          <div className="pur-card-bot">
            <span className="muted small">
              {p.kind === 'renewal' ? t('Renewal') : t('New purchase')} · {latinDigits(p.plan_title ?? '')} · <DateText iso={p.created_at} style="date" />
            </span>
            {p.free ? <Badge tone="neutral">{t('Free')}</Badge> : <strong><MoneyText minor={p.price.minor} asset={p.price.asset} /></strong>}
          </div>
        </li>
      ))}
    </ul>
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
            {p.kind === 'renewal' ? t('Renewal') : t('New purchase')} · {latinDigits(p.plan_title ?? '')}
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
      <FailNotes items={items} showUser={showUser} />
    </>
  )
}


export function FailNotes({ items, showUser }: { items: Purchase[]; showUser: boolean }) {
  const { t } = useT()
  const failed = items.filter((p) => p.state === 'refused' || p.state === 'failed')
  if (failed.length === 0) return null
  return (
    <ul className="pur-fails">
      {failed.map((p) => (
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
  )
}
