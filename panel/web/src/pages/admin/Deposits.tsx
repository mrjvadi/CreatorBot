import { useEffect } from 'react'
import { Link2, Scale } from 'lucide-react'
import { adminLists, type Deposit, type DepositOutcome, type Reconcile } from '../../api'
import { useT } from '../../i18n'
import { amount, Link, n, shortRef } from '../../lib'
import { CopyButton, DataTable, DateText, EmptyState, ErrorState, MoneyText, Notice, Pagination, SearchBox, Skeleton, StatusChip, type Column, type Tone } from '../../ui'
import { FilterChips, lastPage, useHashQuery, useLive, usePageSize } from './shared'

// The incoming TON transactions the watcher looked at, matched or not, plus the
// last ledger/chain comparison. Read only.

export const NOT_CREDITED = 'not_credited'
const FILTERS = [NOT_CREDITED, 'underpaid', 'overpaid', 'no_memo', 'unknown_memo', 'bounced', 'credited', 'all'] as const

type Meta = { tone: Tone; label: string }
// One label per outcome, fa in the dictionary, en here. The tone says how
// much the operator should care: warn = a person probably paid and is waiting
// (underpaid, no/unknown memo, wrong asset), danger = something is broken,
// neutral = nothing to do, ok = paid.
function outcomeMeta(o: DepositOutcome): Meta {
  switch (o) {
    case 'credited': return { tone: 'ok', label: 'Credited' }
    case 'pending_credit': return { tone: 'info', label: 'Credit in progress' }
    case 'underpaid': return { tone: 'warn', label: 'Underpaid' }
    case 'no_memo': return { tone: 'warn', label: 'No memo' }
    case 'unknown_memo': return { tone: 'warn', label: 'Unknown memo' }
    case 'wrong_asset': return { tone: 'warn', label: 'Wrong asset' }
    case 'predates_request': return { tone: 'warn', label: 'Older than the request' }
    case 'already_decided': return { tone: 'neutral', label: 'Request already decided' }
    case 'bounced': return { tone: 'neutral', label: 'Bounced' }
    case 'aborted': return { tone: 'danger', label: 'Failed on chain' }
    case 'not_final': return { tone: 'warn', label: 'Never finalised' }
    case 'wallet_refused': return { tone: 'danger', label: 'Wallet refused' }
    default: return { tone: 'neutral', label: String(o) }
  }
}

const FILTER_LABEL: Record<string, string> = {
  [NOT_CREDITED]: 'Not credited',
  underpaid: 'Underpaid',
  overpaid: 'Overpaid',
  no_memo: 'No memo',
  unknown_memo: 'Unknown memo',
  bounced: 'Bounced',
  credited: 'Credited',
  all: 'All',
}

export function DepositsPanel() {
  const { t, tn } = useT()
  const [qs, setQs] = useHashQuery()
  const f = qs.get('outcome') ?? NOT_CREDITED
  const filter = (FILTERS as readonly string[]).includes(f) ? f : NOT_CREDITED
  const q = qs.get('q') ?? ''
  const pageSize = usePageSize()
  const page = Math.max(1, Number(qs.get('page')) || 1)
  const list = useLive(
    () => adminLists.deposits({ q, status: filter === 'all' ? undefined : filter, limit: pageSize, offset: (page - 1) * pageSize }),
    [q, filter, page, pageSize],
    30_000,
  )
  const total = list.data?.total ?? 0
  useEffect(() => {
    if (list.data && list.data.items.length === 0 && page > 1) {
      const last = lastPage(list.data.total, pageSize)
      setQs({ page: last > 1 ? String(last) : null }, true)
    }
  }, [list.data, page, pageSize, setQs])

  const columns: Column<Deposit>[] = [
    { key: 'amount', header: t('Amount'), primary: true, nowrap: true, cell: (x) => (
      <span className="tp-amount">
        <MoneyText minor={x.amount.minor} asset={x.amount.asset} />
        {x.requested && x.requested.minor !== x.amount.minor && <span className="muted small dep-asked">{t('Asked: {amount} TON', { amount: amount(x.requested.minor) })}</span>}
      </span>
    ) },
    { key: 'outcome', header: t('Status'), status: true, nowrap: true, cell: (x) => <OutcomeChip x={x} /> },
    {
      key: 'hash',
      header: t('Transaction'),
      cell: (x) => (
        <span className="tp-ref">
          <code className="ltr" dir="ltr" title={x.hash}>{shortRef(x.hash)}</code>
          <CopyButton value={x.hash} label={t('Copy transaction hash')} />
        </span>
      ),
    },
    {
      key: 'topup',
      header: t('Top-up'),
      nowrap: true,
      cell: (x) =>
        x.topup_id ? (
          <Link to={`/admin/topups?status=all&q=${encodeURIComponent(x.memo || '')}`} title={x.memo}>
            <span className="dep-link"><Link2 aria-hidden />#{n(x.topup_id)}</span>
          </Link>
        ) : (
          <span className="muted">—</span>
        ),
    },
    { key: 'time', header: t('Received'), nowrap: true, cell: (x) => <DateText iso={x.time} style="datetime" /> },
    {
      key: 'source',
      header: t('From'),
      hideOnCard: true,
      cell: (x) => (
        <span className="tp-ref">
          <code className="ltr" dir="ltr" title={x.source}>{shortRef(x.source, 8, 6)}</code>
          <CopyButton value={x.source} label={t('Copy source address')} />
        </span>
      ),
    },
    {
      key: 'comment',
      header: t('Comment'),
      hideOnCard: true,
      nowrap: true,
      cell: (x) => (x.comment ? <code className="ltr dep-comment" dir="ltr" title={x.comment}>{shortRef(x.comment, 7, 4)}</code> : <span className="muted">—</span>),
    },
  ]

  return (
    <div className="stack">
      <ReconcileCard r={list.data?.reconcile} watching={list.data?.watching} loading={list.loading} />
      <Notice tone="info">{t('Read only. To settle one of these, approve the matching request or contact the payer.')}</Notice>
      <div className={'admin-list admin-topups dep-list' + (list.refreshing ? ' is-refreshing' : '')} aria-busy={list.refreshing || undefined}>
        {list.loading ? (
          <Skeleton.List rows={5} />
        ) : list.error || !list.data ? (
          <ErrorState error={list.error} onRetry={list.reload} />
        ) : (
          <DataTable
            caption={t('Deposits')}
            rows={list.data.items}
            rowKey={(x) => x.hash}
            columns={columns}
            rowClass={(x) => (outcomeMeta(x.outcome).tone === 'danger' ? 'row-warn' : undefined)}
            toolbar={
              <>
                <FilterChips
                  label={t('Deposit outcome')}
                  value={filter}
                  onChange={(id) => setQs({ outcome: id === NOT_CREDITED ? null : id, page: null })}
                  items={FILTERS.map((id) => ({ id, label: t(FILTER_LABEL[id]!) }))}
                />
                <SearchBox value={q} onSearch={(v) => setQs({ q: v || null, page: null }, true)} label={t('Search deposits')} placeholder={t('Hash, memo or address')} />
                <span className="toolbar-count muted small" role="status" aria-live="polite">
                  {tn('{n} deposit', '{n} deposits', total, { n: n(total) })}
                </span>
              </>
            }
            empty={
              q || filter !== NOT_CREDITED ? (
                <EmptyState icon={Scale} title={t('No results')}>{t('Nothing matches. Change the filter or the search.')}</EmptyState>
              ) : (
                <EmptyState icon={Scale} title={t('Every deposit was matched')}>{t('No incoming TON transfer is waiting for a person.')}</EmptyState>
              )
            }
            footer={<Pagination page={page} pageSize={pageSize} total={total} onPage={(p) => setQs({ page: p > 1 ? String(p) : null })} />}
          />
        )}
      </div>
    </div>
  )
}

function OutcomeChip({ x }: { x: Deposit }) {
  const { t } = useT()
  const m = outcomeMeta(x.outcome)
  return (
    <span title={x.detail || undefined}>
      <StatusChip tone={m.tone}>{t(m.label)}</StatusChip>
    </span>
  )
}

// ReconcileCard: «on-chain X, credited Y, unmatched Z, difference D». Warn
// when the chain holds more than the ledger explains or the check could not
// run; danger when the ledger owes more than the chain holds.
export function ReconcileCard({ r, watching, loading }: { r?: Reconcile; watching?: boolean; loading: boolean }) {
  const { t } = useT()
  if (loading) return null
  if (watching === false) {
    return <Notice tone="info" title={t('Automatic deposits are off')}>{t('Set TON_DEPOSIT_ADDRESS on creator to turn on the watcher and the balance check.')}</Notice>
  }
  if (!r) {
    return <Notice tone="info" title={t('Balance check')}>{t('The first comparison of the deposit address with the ledger has not run yet.')}</Notice>
  }
  const tone = r.status === 'ok' ? 'ok' : r.status === 'shortfall' ? 'error' : r.status === 'lagging' ? 'info' : 'warn'
  const title =
    r.status === 'ok' ? t('Ledger and chain agree')
    : r.status === 'shortfall' ? t('The ledger owes more than the deposit address holds')
    : r.status === 'surplus' ? t('The deposit address holds more than the ledger explains')
    : r.status === 'lagging' ? t('The watcher is catching up with the chain')
    : t('The balance check could not run')
  const Cell = ({ label, minor, strong }: { label: string; minor: number; strong?: boolean }) => (
    <div className={'rec-cell' + (strong ? ' rec-strong' : '')}>
      <dt>{label}</dt>
      <dd><MoneyText minor={minor} asset="TON" /></dd>
    </div>
  )
  return (
    <Notice tone={tone} title={title}>
      <dl className="rec-grid">
        <Cell label={t('On chain')} minor={r.on_chain} />
        <Cell label={t('Credited')} minor={r.credited} />
        <Cell label={t('Unmatched')} minor={r.unmatched} />
        {r.status === 'shortfall'
          ? <Cell label={t('Shortfall')} minor={r.shortfall} strong />
          : <Cell label={t('Difference')} minor={r.difference} strong={r.status !== 'ok'} />}
      </dl>
      <p className="rec-foot small">
        <span>{t('Checked')} <DateText iso={r.at} style="relative" /></span>
        {r.status === 'error' && r.detail && <span className="ltr" dir="ltr"> · {r.detail}</span>}
      </p>
    </Notice>
  )
}
