import { useMe } from '../../App'
import { can } from '../../access'
import { useEffect, useState } from 'react'
import { Check, Clock, CreditCard, Download, TriangleAlert, X } from 'lucide-react'
import { adminLists, api, type Topup } from '../../api'
import { useT } from '../../i18n'
import { n, shortRef } from '../../lib'
import { Badge, Button, CopyButton, DataTable, DateText, Dialog, EmptyState, ErrorState, Field, LinkButton, MoneyText, PageHeader, Pagination, SearchBox, Skeleton, StatusChip, Tabs, Textarea, useToast, type Column } from '../../ui'
import { ageHours, useFail, useHashQuery, useLive, UserId, lastPage, usePageSize } from './shared'
import { QueueCard } from './QueueCard'
import { downloadCsv, tonOf } from './moneyCsv'
import '../../styles/pages/admin.css'
import '../../styles/pages/admin-money.css'

const TABS = ['pending', 'approved', 'rejected', 'all'] as const
type Tab = (typeof TABS)[number]
const PRESETS = ['Invalid receipt', 'Amount does not match', 'Duplicate request', 'Payment not received']

function method(m: string, t: (k: string) => string): string {
  const k = ({ card: 'Card transfer', crypto: 'Crypto', other: 'Other' } as Record<string, string>)[m]
  return k ? t(k) : m
}

export function AdminTopupsPage() {
  const { t } = useT()
  const [qs, setQs] = useHashQuery()
  const tab: Tab = (TABS as readonly string[]).includes(qs.get('status') ?? '') ? (qs.get('status') as Tab) : 'pending'
  const stats = useLive(() => api.admin.stats(), [], 30_000)
  const pendingN = stats.data?.pending_topups
  const tabs = [
    { id: 'pending', label: <>{t('Pending')}{pendingN !== undefined && pendingN > 0 && <Badge tone="warn">{n(pendingN)}</Badge>}</> },
    { id: 'approved', label: t('Approved') },
    { id: 'rejected', label: t('Rejected') },
    { id: 'all', label: t('All') },
  ]
  return (
    <>
      <PageHeader title={t('Top-up requests')} lead={t('Review and confirm users’ payments.')} />
      <Tabs label={t('Top-up requests')} items={tabs} value={tab} onChange={(id) => setQs({ status: id === 'pending' ? null : id, page: null, q: null, outcome: null })} />
      <RequestsView tab={tab} onDecided={stats.reload} />
    </>
  )
}

function RequestsView({ tab, onDecided }: { tab: Tab; onDecided: () => void }) {
  const mayDecide = can(useMe(), 'finance_decide')
  const { t, tn } = useT()
  const toast = useToast()
  const fail = useFail()
  const [qs, setQs] = useHashQuery()
  const q = qs.get('q') ?? ''
  const pageSize = usePageSize()
  const page = Math.max(1, Number(qs.get('page')) || 1)
  const list = useLive(() => adminLists.topups({ q, status: tab, limit: pageSize, offset: (page - 1) * pageSize }), [q, tab, page, pageSize], 30_000)
  const [decide, setDecide] = useState<{ x: Topup; approve: boolean } | null>(null)
  const [busy, setBusy] = useState<number | null>(null)
  const total = list.data?.total ?? list.data?.items.length ?? 0
  useEffect(() => {
    if (list.data && list.data.items.length === 0 && page > 1) {
      const last = lastPage(list.data.total ?? 0, pageSize)
      setQs({ page: last > 1 ? String(last) : null }, true)
    }
  }, [list.data, page, pageSize, setQs])

  async function submit(note: string) {
    if (!decide) return
    const { x, approve } = decide
    setBusy(x.id)
    try {
      await api.admin.decide(x.id, approve, note)
      toast('ok', t(approve ? 'Top-up approved' : 'Top-up rejected'))
      setDecide(null)
      list.reload()
      onDecided()
    } catch (e) {
      fail(e)
      setDecide(null)
      list.reload()
    } finally {
      setBusy(null)
    }
  }

  const columns: Column<Topup>[] = [
    { key: 'amount', header: t('Amount'), primary: true, nowrap: true, cell: (x) => <span className="tp-amount"><MoneyText minor={x.amount.minor} asset={x.amount.asset} /></span> },
    { key: 'state', header: t('Status'), status: true, nowrap: true, cell: (x) => <StateChip x={x} /> },
    { key: 'user', header: t('User'), cell: (x) => <UserId id={x.user} /> },
    { key: 'method', header: t('Method'), nowrap: true, cell: (x) => <span>{method(x.method, t)}</span> },
    {
      key: 'ref',
      header: t('Reference'),
      cell: (x) =>
        x.reference ? (
          <span className="tp-ref">
            <code className="ltr" dir="ltr" title={x.reference}>{shortRef(x.reference)}</code>
            <CopyButton value={x.reference} label={t('Copy reference')} />
          </span>
        ) : (
          <span className="muted">—</span>
        ),
    },
    { key: 'date', header: t('Requested'), hideOnCard: true, nowrap: true, cell: (x) => <DateText iso={x.created_at} style="datetime" /> },
  ]

  const exportCsv = () =>
    downloadCsv(
      'topups',
      [t('Amount'), 'asset', t('Status'), t('User'), t('Method'), t('Reference'), t('Requested')],
      (list.data?.items ?? []).map((x) => [tonOf(x.amount.minor), x.amount.asset, t(x.state === 'approved' ? 'Approved' : x.state === 'rejected' ? 'Rejected' : x.state === 'crediting' ? 'Crediting' : 'Pending'), x.user, method(x.method, t), x.reference, x.created_at]),
    )
  const searchBar = (
    <div className="mn-bar mn-gap">
      <SearchBox value={q} onSearch={(v) => setQs({ q: v || null, page: null }, true)} label={t('Search top-ups')} placeholder={t('User id or reference')} />
      <span className="toolbar-count muted small" role="status" aria-live="polite">
        {tn('{n} request', '{n} requests', total, { n: n(total) })}
      </span>
      <Button variant="secondary" icon={Download} disabled={!list.data || list.data.items.length === 0} onClick={exportCsv}>
        {t('Export CSV')}
      </Button>
    </div>
  )
  const empty =
    q ? (
      <EmptyState icon={CreditCard} title={t('No results')} action={<Button variant="secondary" onClick={() => setQs({ q: null, page: null })}>{t('Clear filters')}</Button>}>
        {t('Nothing matches your search. Clear it to see everything.')}
      </EmptyState>
    ) : tab === 'pending' ? (
      <EmptyState icon={Check} title={t('All requests have been reviewed')} action={<LinkButton to="/admin/topups?status=approved" variant="secondary">{t('See approved ones')}</LinkButton>} />
    ) : (
      <EmptyState icon={CreditCard} title={t('Nothing here')} />
    )
  const pager = <Pagination page={page} pageSize={pageSize} total={total} onPage={(p) => setQs({ page: p > 1 ? String(p) : null })} />

  return (
    <>
      {searchBar}
      <div className={'admin-list admin-topups' + (list.refreshing ? ' is-refreshing' : '')} aria-busy={list.refreshing || undefined}>
        {list.loading ? (
          <Skeleton.List rows={5} />
        ) : list.error || !list.data ? (
          <ErrorState error={list.error} onRetry={list.reload} />
        ) : tab === 'pending' && list.data.items.length > 0 ? (
          <>
            <ul className="qc-grid">
              {list.data.items.map((x) => {
                const late = x.state === 'pending' && ageHours(x.created_at) > 24
                return (
                  <li key={x.id}>
                    <QueueCard
                      id={'tp-h-' + x.id}
                      tone={late ? 'warn' : undefined}
                      head={
                        <>
                          <p className="qc-amount" id={'tp-h-' + x.id}><MoneyText minor={x.amount.minor} asset={x.amount.asset} /></p>
                          <StateChip x={x} />
                          <span className="qc-when muted small"><DateText iso={x.created_at} style="datetime" /></span>
                        </>
                      }
                      actions={!mayDecide ? undefined :
                        x.state === 'crediting' ? (
                          <Button variant="primary" icon={Check} disabled={busy === x.id} onClick={() => setDecide({ x, approve: true })}>{t('Finish crediting')}</Button>
                        ) : (
                          <>
                            <Button variant="primary" icon={Check} disabled={busy === x.id} onClick={() => setDecide({ x, approve: true })}>{t('Approve')}</Button>
                            <Button variant="danger" icon={X} disabled={busy === x.id} onClick={() => setDecide({ x, approve: false })}>{t('Reject')}</Button>
                          </>
                        )
                      }
                    >
                      <dl className="qc-facts">
                        <dt>{t('User')}</dt>
                        <dd><UserId id={x.user} /></dd>
                        <dt>{t('Method')}</dt>
                        <dd>{method(x.method, t)}</dd>
                        <dt>{t('Reference')}</dt>
                        <dd>
                          {x.reference ? (
                            <span className="tp-ref"><code className="ltr" dir="ltr" title={x.reference}>{shortRef(x.reference)}</code><CopyButton value={x.reference} label={t('Copy reference')} /></span>
                          ) : '—'}
                        </dd>
                      </dl>
                      {late && <p className="qc-late"><TriangleAlert aria-hidden />{t('In the queue for more than 24 hours')}</p>}
                    </QueueCard>
                  </li>
                )
              })}
            </ul>
            {pager}
          </>
        ) : (
          <div>
            <DataTable
              caption={t('Top-up requests')}
              rows={list.data.items}
              rowKey={(x) => String(x.id)}
              columns={columns}
              rowClass={(x) => (x.state === 'pending' && ageHours(x.created_at) > 24 ? 'row-warn' : undefined)}
              actions={!mayDecide ? undefined : (x) =>
                x.state === 'crediting' ? (
                  <span className="tp-actions">
                    <Button variant="secondary" size="sm" icon={Check} disabled={busy === x.id} onClick={() => setDecide({ x, approve: true })}>
                      {t('Finish crediting')}
                    </Button>
                  </span>
                ) : x.state === 'pending' ? (
                  <span className="tp-actions">
                    <Button variant="primary" size="sm" icon={Check} disabled={busy === x.id} onClick={() => setDecide({ x, approve: true })}>
                      {t('Approve')}
                    </Button>
                    <Button variant="danger" size="sm" icon={X} disabled={busy === x.id} onClick={() => setDecide({ x, approve: false })}>
                      {t('Reject')}
                    </Button>
                  </span>
                ) : null
              }
              empty={empty}
              footer={pager}
            />
          </div>
        )}
      </div>
      <DecideDialog d={decide} busy={busy !== null} onClose={() => setDecide(null)} onSubmit={(note) => void submit(note)} />
    </>
  )
}

function StateChip({ x }: { x: Topup }) {
  const { t } = useT()
  if (x.state === 'approved') return <StatusChip tone="ok">{t('Approved')}</StatusChip>
  if (x.state === 'rejected') return <StatusChip tone="danger">{t('Rejected')}</StatusChip>
  if (x.state === 'crediting') return <StatusChip tone="warn" icon={Clock}>{t('Crediting')}</StatusChip>
  const late = ageHours(x.created_at) > 24
  return (
    <StatusChip tone={late ? 'warn' : 'neutral'} icon={Clock}>
      <DateText iso={x.created_at} style="relative" />
    </StatusChip>
  )
}

function DecideDialog({ d, busy, onClose, onSubmit }: { d: { x: Topup; approve: boolean } | null; busy: boolean; onClose: () => void; onSubmit: (note: string) => void }) {
  const { t } = useT()
  const [note, setNote] = useState('')
  const [touched, setTouched] = useState(false)
  useEffect(() => {
    if (d) {
      setNote('')
      setTouched(false)
    }
  }, [d])
  if (!d) return <Dialog open={false} onClose={onClose} title="" />
  const { x, approve } = d
  const missing = !approve && !note.trim()
  function go() {
    setTouched(true)
    if (missing) return
    onSubmit(note.trim())
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={approve ? t('Approve top-up #{id}', { id: x.id }) : t('Reject top-up #{id}', { id: x.id })}
      icon={approve ? Check : X}
      danger={!approve}
      actions={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t('Cancel')}
          </Button>
          <Button variant={approve ? 'primary' : 'danger-solid'} loading={busy} onClick={go}>
            {approve ? t('Approve and add to wallet') : t('Reject request')}
          </Button>
        </>
      }
    >
      <div className="stack-sm">
        <dl className="kv kv-card">
          <dt>{t('Amount')}</dt>
          <dd><MoneyText minor={x.amount.minor} asset={x.amount.asset} /></dd>
          <dt>{t('User')}</dt>
          <dd><UserId id={x.user} /></dd>
          <dt>{t('Method')}</dt>
          <dd>{method(x.method, t)}</dd>
          <dt>{t('Reference')}</dt>
          <dd>{x.reference ? <code className="ltr" dir="ltr">{x.reference}</code> : '—'}</dd>
        </dl>
        {approve ? (
          <p className="dlg-consequence">{t('{amount} is added to the user’s wallet at once.', { amount: `${n(x.amount.minor / 1e9)} ${x.amount.asset}` })}</p>
        ) : (
          <div className="chips" role="group" aria-label={t('Common reasons')}>
            {PRESETS.map((p) => (
              <button key={p} type="button" className="fchip" aria-pressed={note === t(p)} onClick={() => setNote(t(p))}>
                {t(p)}
              </button>
            ))}
          </div>
        )}
        <Field label={approve ? t('Note (optional)') : t('Reason')} required={!approve} error={touched && missing ? t('Write the reason; the user will see it') : null}>
          <Textarea data-initial="" rows={3} value={note} onChange={(e) => setNote(e.target.value)} />
        </Field>
      </div>
    </Dialog>
  )
}
