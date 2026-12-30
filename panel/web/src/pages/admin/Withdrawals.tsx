import { useMe } from '../../App'
import { can } from '../../access'
import { useEffect, useRef, useState } from 'react'
import { AlertTriangle, Ban, Check, ChevronDown, Clock, Hourglass, Play, ShieldAlert, X } from 'lucide-react'
import { adminWithdrawals, ApiError, type StatementEntry, type Withdrawal, type WithdrawStatus } from '../../api'
import { useT } from '../../i18n'
import { exactAmount, n, shortRef } from '../../lib'
import { Badge, Button, CopyButton, CopyField, DateText, Dialog, EmptyState, ErrorState, Field, MoneyText, Notice, PageHeader, Skeleton, StatusChip, Tabs, TextInput, Textarea, useToast, type Tone } from '../../ui'
import { ageHours, useFail, useHashQuery, useLive, UserId } from './shared'
import '../../styles/pages/admin.css'
import { QueueCard, Steps, type StepState } from './QueueCard'
import '../../styles/pages/admin-money.css'
import '../../styles/pages/admin-withdrawals.css'

const TABS: WithdrawStatus[] = ['pending', 'processing', 'sent', 'rejected', 'cancelled']
const STUCK_HOURS = 1
const LATE_HOURS = 24
const REASONS = ['Invalid or incomplete address', 'Exchange address needs a comment and none was given', 'Suspicious balance source']

// The wallet's own rule for a usable hash (walletapi.validTxHash).
const HASH_OK = /^[A-Za-z0-9+/=_-]{1,128}$/

function reasonOf(e: unknown): string {
  return e instanceof ApiError ? e.reason : ''
}

export function AdminWithdrawalsPage() {
  const { t } = useT()
  const [qs, setQs] = useHashQuery()
  const tab = (TABS as string[]).includes(qs.get('status') ?? '') ? (qs.get('status') as WithdrawStatus) : 'pending'
  const counts = useLive(() => adminWithdrawals.counts(), [], 30_000)
  const c = counts.data
  const cnt = (v: number | undefined, more = false) => (v === undefined ? null : v > 0 || more ? <Badge tone="neutral">{n(v)}{more ? '+' : ''}</Badge> : null)
  const tabs = [
    { id: 'pending', label: <>{t('Awaiting review')}{c && c.pending > 0 && <Badge tone="warn">{n(c.pending)}</Badge>}</> },
    { id: 'processing', label: <>{t('Processing')}{c && c.processing > 0 && <Badge tone="warn">{n(c.processing)}</Badge>}</> },
    { id: 'sent', label: <>{t('Sent')}{cnt(c?.sent)}</> },
    { id: 'rejected', label: <>{t('Rejected')}{cnt(c?.rejected, c?.rejected_more)}</> },
    { id: 'cancelled', label: <>{t('Cancelled')}{cnt(c?.cancelled, c?.cancelled_more)}</> },
  ]
  return (
    <>
      <PageHeader title={t('Withdrawals')} lead={t('Users’ TON withdrawal requests. Every payout has three steps, in this order.')} />
      <Tabs label={t('Withdrawal status')} items={tabs} value={tab} onChange={(id) => setQs({ status: id === 'pending' ? null : id })} />
      <Queue tab={tab} onChanged={counts.reload} goto={(s) => setQs({ status: s === 'pending' ? null : s })} />
    </>
  )
}

type Dlg = { kind: 'claim' | 'hash' | 'reject'; w: Withdrawal } | null

function Queue({ tab, onChanged, goto }: { tab: WithdrawStatus; onChanged: () => void; goto: (s: WithdrawStatus) => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const list = useLive(() => adminWithdrawals.list(tab), [tab], 30_000)
  const [extra, setExtra] = useState<Withdrawal[]>([])
  const [cursor, setCursor] = useState<number | undefined>(undefined)
  const [loadingMore, setLoadingMore] = useState(false)
  const [dlg, setDlg] = useState<Dlg>(null)
  const [busy, setBusy] = useState<number | null>(null)
  const [notice, setNotice] = useState<string | null>(null)

  useEffect(() => {
    setExtra([])
    setCursor(list.data?.next_before)
  }, [list.data])
  useEffect(() => setNotice(null), [tab])

  const items = list.data ? [...list.data.items, ...extra.filter((x) => !list.data!.items.some((y) => y.id === x.id))] : []

  async function more() {
    if (!cursor) return
    setLoadingMore(true)
    try {
      const p = await adminWithdrawals.list(tab, cursor)
      setExtra((e) => [...e, ...p.items])
      setCursor(p.next_before)
    } catch (e) {
      fail(e)
    } finally {
      setLoadingMore(false)
    }
  }

  function refresh() {
    list.reload()
    onChanged()
  }

  // A refusal the wallet explains in words: someone decided first, or the row
  // is no longer in the state this step needs. Either way the list refreshes.
  function stale(e: unknown): boolean {
    const r = reasonOf(e)
    if (r === 'already_decided') {
      setNotice(t('This request was already settled by someone else, so nothing was changed. The list is refreshed.') + (e instanceof ApiError && e.message ? ' ' + e.message : ''))
    } else if (r === 'not_claimed' || r === 'not_cancellable' || r === 'withdrawal_not_found') {
      setNotice(t('This request cannot take that step now. The list is refreshed.'))
    } else return false
    setDlg(null)
    refresh()
    return true
  }

  async function claim(w: Withdrawal) {
    setBusy(w.id)
    try {
      await adminWithdrawals.claim(w.id)
      toast('ok', t('Payout started'))
      setDlg(null)
      goto('processing')
      refresh()
    } catch (e) {
      if (!stale(e)) {
        fail(e)
        setDlg(null)
      }
    } finally {
      setBusy(null)
    }
  }

  // Returns the message to show on the field, or null when it went through.
  async function record(w: Withdrawal, hash: string): Promise<string | null> {
    setBusy(w.id)
    try {
      await adminWithdrawals.approve(w.id, hash)
      toast('ok', t('Payment recorded'))
      setDlg(null)
      refresh()
      return null
    } catch (e) {
      const r = reasonOf(e)
      if (r === 'duplicate_tx_hash') return t('This hash already settles another withdrawal.')
      if (r === 'bad_tx_hash') return t('This is not a usable hash: use letters, digits and + / = - _ only, no spaces, up to 128 characters.')
      if (!stale(e)) fail(e)
      return null
    } finally {
      setBusy(null)
    }
  }

  async function reject(w: Withdrawal, reason: string): Promise<string | null> {
    setBusy(w.id)
    try {
      await adminWithdrawals.reject(w.id, reason)
      toast('ok', t('Withdrawal rejected'))
      setDlg(null)
      refresh()
      return null
    } catch (e) {
      if (reasonOf(e) === 'bad_reason') return t('The reason is too long (500 characters at most)')
      if (!stale(e)) fail(e)
      return null
    } finally {
      setBusy(null)
    }
  }

  const empty =
    tab === 'pending' ? <EmptyState icon={Check} title={t('Payout queue is empty')} />
    : tab === 'processing' ? <EmptyState icon={Check} title={t('No payout is open')} />
    : <EmptyState icon={Ban} title={t('Nothing here')} />

  return (
    <div className={'wd-list' + (list.refreshing ? ' is-refreshing' : '')} aria-busy={list.refreshing || undefined}>
      {notice && (
        <Notice tone="warn" title={t('Already settled')} onDismiss={() => setNotice(null)}>
          {notice}
        </Notice>
      )}
      {list.loading ? (
        <Skeleton.List rows={3} />
      ) : list.error || !list.data ? (
        <ErrorState error={list.error} onRetry={list.reload} />
      ) : items.length === 0 ? (
        empty
      ) : (
        <>
          <ul className="qc-grid wd-cards">
            {items.map((w) => (
              <li key={w.id}>
                <Card w={w} busy={busy === w.id} onClaim={() => setDlg({ kind: 'claim', w })} onHash={() => setDlg({ kind: 'hash', w })} onReject={() => setDlg({ kind: 'reject', w })} />
              </li>
            ))}
          </ul>
          {cursor ? (
            <div className="wd-more">
              <Button variant="secondary" loading={loadingMore} onClick={() => void more()}>
                {t('Show more')}
              </Button>
            </div>
          ) : null}
        </>
      )}
      <ClaimDialog d={dlg?.kind === 'claim' ? dlg.w : null} busy={busy !== null} onClose={() => setDlg(null)} onConfirm={(w) => void claim(w)} />
      <HashDialog d={dlg?.kind === 'hash' ? dlg.w : null} busy={busy !== null} onClose={() => setDlg(null)} onSubmit={record} />
      <RejectDialog d={dlg?.kind === 'reject' ? dlg.w : null} busy={busy !== null} onClose={() => setDlg(null)} onSubmit={reject} />
    </div>
  )
}

// ── a request ──────────────────────────────────────────────────────────────

function StatusBadge({ w }: { w: Withdrawal }) {
  const { t } = useT()
  const m: Record<WithdrawStatus, { tone: Tone; label: string; icon: typeof Clock }> = {
    pending: { tone: 'warn', label: t('Awaiting review'), icon: Clock },
    processing: { tone: 'warn', label: t('Processing'), icon: Hourglass },
    sent: { tone: 'ok', label: t('Sent'), icon: Check },
    rejected: { tone: 'danger', label: t('Rejected'), icon: X },
    cancelled: { tone: 'neutral', label: t('Cancelled'), icon: Ban },
  }
  const x = m[w.status]
  return <StatusChip tone={x.tone} icon={x.icon}>{x.label}</StatusChip>
}

function Card({ w, busy, onClaim, onHash, onReject }: { w: Withdrawal; busy: boolean; onClaim: () => void; onHash: () => void; onReject: () => void }) {
  const mayDecide = can(useMe(), 'finance_decide')
  const { t } = useT()
  const open = w.status === 'pending' || w.status === 'processing'
  const late = w.status === 'pending' && ageHours(w.created_at) > LATE_HOURS
  const stuck = w.status === 'processing' && !!w.claimed_at && ageHours(w.claimed_at) > STUCK_HOURS
  return (
    <QueueCard
      id={'wd-h-' + w.id}
      className={'wd-card wd-' + w.status}
      tone={late || stuck ? 'warn' : w.status === 'processing' ? 'accent' : undefined}
      head={
        <>
          <h3 id={'wd-h-' + w.id} className="qc-title">{t('Request #{id}', { id: n(w.id) })}</h3>
          <StatusBadge w={w} />
          <span className="muted small qc-when"><DateText iso={w.created_at} style="relative" /></span>
        </>
      }
      steps={open || w.status === 'sent' ? <Steps label={t('Withdrawal steps')} items={stepsOf(w.status, t)} /> : null}
    >
      <div className="wd-user">
        <span className="muted small">{t('Telegram id')}</span>
        <UserId id={String(w.telegram_id)} />
      </div>

      {w.status === 'pending' && (
        <dl className="kv kv-card wd-sum">
          <dt>{t('Withdrawn amount')}</dt>
          <dd><MoneyText minor={w.amount.minor} asset={w.amount.asset} /></dd>
          <dt>{t('Fee')}</dt>
          <dd><MoneyText minor={w.fee.minor} asset={w.fee.asset} /></dd>
          <dt>{t('To send')}</dt>
          <dd className="wd-strong"><MoneyText minor={w.payout.minor} asset={w.payout.asset} /></dd>
          <dt>{t('Address')}</dt>
          <dd><code className="ltr" dir="ltr" title={w.address}>{shortRef(w.address, 8, 6)}</code></dd>
        </dl>
      )}
      {late && <p className="wd-note"><Clock aria-hidden />{t('In the queue for more than 24 hours')}</p>}

      {w.status === 'processing' && (
        <section className="wd-pay" aria-label={t('Send this')}>
          <CopyField label={t('Address')} value={w.address} copyLabel={t('Copy address')} />
          <CopyField label={t('Exact amount to send') + ' · ' + w.payout.asset} value={exactAmount(w.payout.minor)} copyLabel={t('Copy exact amount')} />
          {w.memo ? <CopyField label={t('Comment (memo)')} value={w.memo} copyLabel={t('Copy comment')} /> : (
            <div className="cf"><span className="cf-label">{t('Comment (memo)')}</span><p className="wd-nomemo">{t('No comment: leave it empty')}</p></div>
          )}
          <p className="muted small wd-claimer">
            {t('Started by')} <bdi dir="ltr">{(w.claimed_by ?? '').replace(/^user:/, '')}</bdi> · <DateText iso={w.claimed_at} style="relative" />
          </p>
        </section>
      )}
      {stuck && (
        <Notice tone="warn">{t('This payout has been open for more than an hour. If you have sent the TON, record the hash; if not, reject it.')}</Notice>
      )}

      {w.status === 'sent' && (
        <dl className="kv kv-card wd-sum">
          <dt>{t('To send')}</dt>
          <dd className="wd-strong"><MoneyText minor={w.payout.minor} asset={w.payout.asset} /></dd>
          <dt>{t('Transaction hash')}</dt>
          <dd>
            <span className="tp-ref"><code className="ltr" dir="ltr" title={w.tx_hash}>{shortRef(w.tx_hash ?? '', 8, 6)}</code>{w.tx_hash && <CopyButton value={w.tx_hash} label={t('Copy transaction hash')} />}</span>
          </dd>
          <dt>{t('Decided by')}</dt>
          <dd><bdi dir="ltr">{(w.decided_by ?? '').replace(/^user:/, '')}</bdi> · <DateText iso={w.decided_at} style="datetime" /></dd>
        </dl>
      )}
      {w.status === 'rejected' && (
        <dl className="kv kv-card wd-sum">
          <dt>{t('Withdrawn amount')}</dt>
          <dd><MoneyText minor={w.amount.minor} asset={w.amount.asset} /></dd>
          <dt>{t('Reason')}</dt>
          <dd className="wrap">{w.reject_reason || '—'}</dd>
          <dt>{t('Decided by')}</dt>
          <dd><bdi dir="ltr">{(w.decided_by ?? '').replace(/^user:/, '')}</bdi> · <DateText iso={w.decided_at} style="datetime" /></dd>
        </dl>
      )}
      {w.status === 'cancelled' && <p className="muted">{t('Cancelled by the user')}</p>}

      {open && (
        <p className="wd-risk muted small">
          <ShieldAlert aria-hidden />
          {t('Top-ups by card or by hand create balance; check the user’s history before paying a large amount.')}
        </p>
      )}
      <Statement tg={w.telegram_id} />

      {mayDecide && w.status === 'pending' && (
        <div className="qc-actions">
          <Button variant="primary" icon={Play} disabled={busy} onClick={onClaim}>{t('Start payout')}</Button>
          <Button variant="danger" icon={X} disabled={busy} onClick={onReject}>{t('Reject withdrawal')}</Button>
        </div>
      )}
      {mayDecide && w.status === 'processing' && (
        <div className="qc-actions">
          <Button variant="primary" icon={Check} disabled={busy} onClick={onHash}>{t('Record transaction hash')}</Button>
          <Button variant="danger" icon={X} disabled={busy} onClick={onReject}>{t('Reject withdrawal')}</Button>
        </div>
      )}
    </QueueCard>
  )
}

// Start, send, hash. The long names stay as tooltips so the old wording is kept.
function stepsOf(status: WithdrawStatus, t: (k: string) => string): { label: string; state: StepState; hint: string }[] {
  const at = status === 'pending' ? 0 : status === 'processing' ? 1 : 3
  const st = (i: number): StepState => (i < at ? 'done' : i === at ? 'current' : 'todo')
  return [
    { label: t('Start'), state: st(0), hint: t('Start payout') },
    { label: t('Send'), state: st(1), hint: t('Send the TON from your own wallet') },
    { label: t('Hash'), state: st(2), hint: t('Record the transaction hash') },
  ]
}

// ── the user's recent statement ────────────────────────────────────────────

function reasonLabel(r: string, t: (k: string) => string): string {
  const k = ({ deposit: 'Deposit', p2p: 'Transfer', manual_credit: 'Manual balance credit', 'withdraw.hold': 'Withdrawal hold', 'withdraw.release': 'Hold released', 'withdraw.sent': 'Withdrawal sent' } as Record<string, string>)[r]
  return k ? t(k) : r
}

function Statement({ tg }: { tg: number }) {
  const { t } = useT()
  const [open, setOpen] = useState(false)
  const [state, setState] = useState<{ rows: StatementEntry[] } | 'error' | null>(null)
  const asked = useRef(false)
  useEffect(() => {
    if (!open || asked.current) return
    asked.current = true
    adminWithdrawals.statement(tg).then((s) => setState({ rows: s.entries }), () => setState('error'))
  }, [open, tg])
  return (
    <div className="wd-stmt">
      <button type="button" className="wd-stmt-btn" aria-expanded={open} onClick={() => setOpen((o) => !o)}>
        <ChevronDown aria-hidden />
        {open ? t('Hide statement') : t('Recent statement')}
      </button>
      {open && (
        <div role="region" aria-label={t('Recent statement')}>
          {state === null ? (
            <Skeleton.List rows={2} />
          ) : state === 'error' ? (
            <p className="muted small">{t('The statement is not available.')}</p>
          ) : state.rows.length === 0 ? (
            <p className="muted small">{t('No movements yet.')}</p>
          ) : (
            <ul className="wd-stmt-rows">
              {state.rows.map((r) => {
                const neg = r.amount.minor.startsWith('-')
                return (
                  <li key={r.seq}>
                    <span className="wd-stmt-r">{reasonLabel(r.reason, t)}</span>
                    <span className={'wd-stmt-a ' + (neg ? 'neg' : 'pos')}><bdi dir="ltr">{neg ? '−' : '+'}<MoneyText minor={r.amount.minor.replace(/^-/, '')} asset={r.amount.asset} /></bdi></span>
                    <span className="muted small"><DateText iso={r.at} style="datetime" /></span>
                    <span className="muted small">{t('Balance after')} <MoneyText minor={r.balance_after.minor} asset={r.balance_after.asset} /></span>
                  </li>
                )
              })}
            </ul>
          )}
        </div>
      )}
    </div>
  )
}

// ── dialogs ────────────────────────────────────────────────────────────────

function ClaimDialog({ d, busy, onClose, onConfirm }: { d: Withdrawal | null; busy: boolean; onClose: () => void; onConfirm: (w: Withdrawal) => void }) {
  const { t } = useT()
  if (!d) return <Dialog open={false} onClose={onClose} title="" />
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('Start payout #{id}', { id: n(d.id) })}
      icon={AlertTriangle}
      danger
      actions={
        <>
          <button type="button" data-ui="btn" className="btn btn-secondary" data-initial="" onClick={onClose}>{t('Cancel')}</button>
          <Button variant="primary" loading={busy} onClick={() => onConfirm(d)}>{t('Start payout')}</Button>
        </>
      }
    >
      <div className="stack-sm">
        <p className="dlg-consequence">{t('From this moment the user can no longer cancel the request. Do this BEFORE you send the TON, not after.')}</p>
        <dl className="kv kv-card">
          <dt>{t('Telegram id')}</dt>
          <dd><bdi dir="ltr">{d.telegram_id}</bdi></dd>
          <dt>{t('To send')}</dt>
          <dd className="wd-strong"><MoneyText minor={d.payout.minor} asset={d.payout.asset} /></dd>
        </dl>
        <p className="muted small">{t('After this the address, the exact amount and the comment are shown here for you to send.')}</p>
      </div>
    </Dialog>
  )
}

function HashDialog({ d, busy, onClose, onSubmit }: { d: Withdrawal | null; busy: boolean; onClose: () => void; onSubmit: (w: Withdrawal, hash: string) => Promise<string | null> }) {
  const { t } = useT()
  const [v, setV] = useState('')
  const [err, setErr] = useState<string | null>(null)
  useEffect(() => {
    if (d) {
      setV('')
      setErr(null)
    }
  }, [d])
  if (!d) return <Dialog open={false} onClose={onClose} title="" />
  function check(x: string): string | null {
    if (!x) return t('Enter the transaction hash')
    if (!HASH_OK.test(x)) return t('This is not a usable hash: use letters, digits and + / = - _ only, no spaces, up to 128 characters.')
    return null
  }
  async function go() {
    const x = v.trim()
    const m = check(x)
    setErr(m)
    if (m || !d) return
    setErr(await onSubmit(d, x))
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('Record the hash of #{id}', { id: n(d.id) })}
      icon={Check}
      actions={
        <>
          <Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button>
          <Button variant="primary" loading={busy} onClick={() => void go()}>{t('Record and finish')}</Button>
        </>
      }
    >
      <form className="stack-sm" onSubmit={(e) => { e.preventDefault(); void go() }}>
        <dl className="kv kv-card">
          <dt>{t('Exact amount to send')}</dt>
          <dd className="wd-strong"><MoneyText minor={d.payout.minor} asset={d.payout.asset} /></dd>
          <dt>{t('Address')}</dt>
          <dd><code className="ltr" dir="ltr">{shortRef(d.address, 8, 6)}</code></dd>
        </dl>
        <Field label={t('Transaction hash')} required hint={t('Paste the hash of the transfer you sent: 64 hex characters or base64.')} error={err}>
          <TextInput ltr data-initial="" value={v} onChange={(e) => setV(e.target.value)} onBlur={() => v && setErr(check(v.trim()))} autoComplete="off" autoCapitalize="off" spellCheck={false} />
        </Field>
        <p className="muted small">{t('Recording the hash makes the payout final. It cannot be undone.')}</p>
      </form>
    </Dialog>
  )
}

function RejectDialog({ d, busy, onClose, onSubmit }: { d: Withdrawal | null; busy: boolean; onClose: () => void; onSubmit: (w: Withdrawal, reason: string) => Promise<string | null> }) {
  const { t } = useT()
  const [note, setNote] = useState('')
  const [touched, setTouched] = useState(false)
  const [sure, setSure] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  useEffect(() => {
    if (d) {
      setNote('')
      setTouched(false)
      setSure(false)
      setErr(null)
    }
  }, [d])
  if (!d) return <Dialog open={false} onClose={onClose} title="" />
  const processing = d.status === 'processing'
  const missing = !note.trim()
  async function go() {
    setTouched(true)
    if (missing || (processing && !sure) || !d) return
    setErr(await onSubmit(d, note.trim()))
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('Reject withdrawal #{id}', { id: n(d.id) })}
      icon={X}
      danger
      actions={
        <>
          <button type="button" data-ui="btn" className="btn btn-secondary" data-initial={processing ? '' : undefined} onClick={onClose}>{t('Cancel')}</button>
          <Button variant="danger-solid" loading={busy} disabled={processing && !sure} onClick={() => void go()}>{t('Reject request')}</Button>
        </>
      }
    >
      <div className="stack-sm">
        {processing && (
          <>
            <Notice tone="warn">{t('Only reject if you did NOT send the TON. If you already sent it, rejecting returns the amount to the user and they are paid twice. Record the hash instead.')}</Notice>
            <label className="wd-sure">
              <input type="checkbox" checked={sure} onChange={(e) => setSure(e.target.checked)} />
              <span>{t('I confirm that I have not sent anything')}</span>
            </label>
          </>
        )}
        <div className="chips" role="group" aria-label={t('Common reasons')}>
          {REASONS.map((p) => (
            <button key={p} type="button" className="fchip" aria-pressed={note === t(p)} onClick={() => setNote(t(p))}>{t(p)}</button>
          ))}
        </div>
        <Field label={t('Reason (the user sees it)')} required error={err ?? (touched && missing ? t('Write the reason; the user will see it.') : null)}>
          <Textarea data-initial={processing ? undefined : ''} rows={3} maxLength={500} value={note} onChange={(e) => setNote(e.target.value)} />
        </Field>
      </div>
    </Dialog>
  )
}
