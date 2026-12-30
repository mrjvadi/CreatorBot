import { useCallback, useEffect, useState } from 'react'
import { AlertTriangle, Ban, Check, CircleHelp, Clock, Plus, ShieldAlert, Trash2, X, Zap } from 'lucide-react'
import { ApiError, tgAccounts, type TgAccountDetail, type TgAuditEntry, type TgPolicy, type TgTest } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { Badge, Button, Card, CardHeader, Confirm, DataTable, DateText, EmptyState, ErrorState, Field, IconButton, Notice, PageHeader, Skeleton, StatusChip, TextInput, useToast, type Column, type Tone } from '../../ui'
import { useFail, useLive } from './shared'
import { floodLeft, FullAccessNote, leftText, TgStatus, useNow } from './TgAccounts'
import '../../styles/pages/admin.css'
import '../../styles/pages/tg-accounts.css'

// One Telegram account: status and test, policy, audit, remove
// (design-system/.../pages/operator-tg-accounts.md §2.4).

const RISKY = ['*', 'bots']
const isRisky = (v: string) => RISKY.includes(v.toLowerCase())
const AUDIT_PAGE = 50

type Loaded = { s: 'loading' } | { s: 'ok'; d: TgAccountDetail } | { s: 'gone' } | { s: 'error'; msg: string }

export function AdminTgAccountPage({ name }: { name: string }) {
  const { t } = useT()
  const [st, setSt] = useState<Loaded>({ s: 'loading' })
  const load = useCallback(() => {
    tgAccounts.one(name).then(
      (d) => setSt({ s: 'ok', d }),
      (e) => setSt(e instanceof ApiError && e.reason === 'account_not_found' ? { s: 'gone' } : { s: 'error', msg: e instanceof Error ? e.message : String(e) }),
    )
  }, [name])
  useEffect(() => {
    setSt({ s: 'loading' })
    load()
    const id = window.setInterval(load, 30_000)
    return () => window.clearInterval(id)
  }, [load])

  const back = { to: '/admin/tg-accounts', label: t('Telegram accounts') }
  if (st.s === 'loading')
    return (
      <>
        <PageHeader title={name} back={back} />
        <Skeleton.Page />
      </>
    )
  if (st.s === 'gone')
    return (
      <>
        <PageHeader title={name} back={back} />
        <EmptyState icon={CircleHelp} title={t('This account does not exist')}>
          {t('It may have been removed. Go back to the list.')}
        </EmptyState>
      </>
    )
  if (st.s === 'error')
    return (
      <>
        <PageHeader title={name} back={back} />
        <ErrorState error={st.msg} onRetry={load} />
      </>
    )
  const a = st.d.account
  return (
    <>
      <PageHeader
        title={<bdi dir="ltr">{a.display || a.name}</bdi>}
        lead={a.username ? <bdi dir="ltr">@{a.username}</bdi> : undefined}
        back={back}
        action={<TgStatus a={a} />}
      />
      <FullAccessNote />
      <div className="tg-page">
        <StatusCard d={st.d} />
        <PolicyCard name={name} />
        <AuditCard name={name} />
        <RemoveCard name={name} />
      </div>
    </>
  )
}

// ── status and test ────────────────────────────────────────────────────────

function testError(e: unknown, t: (k: string) => string): string {
  if (e instanceof ApiError) {
    if (e.reason === 'not_logged_in') return t('The account is not logged in.')
    if (e.reason === 'account_busy') return t('Another process is holding this account (for example the tgagent terminal). Close it and try again.')
    if (e.reason === 'telegram_unreachable') return t('Telegram could not be reached.')
    if (e.reason === 'in_use') return t('The account is busy right now. Try again in a moment.')
    if (e.status === 504 || e.code === 'deadline_exceeded') return t('The test took too long.')
  }
  return t('The test failed.')
}

function StatusCard({ d }: { d: TgAccountDetail }) {
  const { t } = useT()
  const a = d.account
  const [busy, setBusy] = useState(false)
  const [res, setRes] = useState<{ ok: TgTest } | { err: string } | null>(null)
  const left = floodLeft(a, useNow(!!a.flood_until))
  async function test() {
    setBusy(true)
    setRes(null)
    try {
      setRes({ ok: await tgAccounts.test(a.name) })
    } catch (e) {
      setRes({ err: testError(e, t) })
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card as="section">
      <CardHeader title={t('Status')} action={<Button variant="secondary" icon={Zap} loading={busy} onClick={() => void test()}>{t('Test the connection')}</Button>} />
      <dl className="kv kv-card">
        <dt>{t('Name')}</dt>
        <dd><code className="ltr" dir="ltr">{a.name}</code></dd>
        <dt>{t('Telegram profile')}</dt>
        <dd>{a.display || '—'}{a.username && <> <bdi dir="ltr" className="muted">@{a.username}</bdi></>}</dd>
        <dt>{t('Last used')}</dt>
        <dd>{a.last_used ? <DateText iso={a.last_used} style="relative" /> : t('Never')}</dd>
        <dt>{t('Proxy')}</dt>
        <dd>{d.proxy ? <code className="ltr" dir="ltr">{d.proxy}</code> : a.proxy_set ? t('Set') : t('No')}</dd>
      </dl>
      {left > 0 && <Notice tone="warn" title={t('Telegram is limiting this account')}>{t('Telegram asked it to wait. It can be used again in {left}.', { left: leftText(left, t) })}</Notice>}
      <div aria-live="polite">
        {res && 'ok' in res && (
          <Notice tone="ok" title={t('The connection works')}>
            <bdi dir="ltr">{res.ok.username ? '@' + res.ok.username : res.ok.name}</bdi> · {t('{n} ms', { n: n(res.ok.duration_ms) })}
          </Notice>
        )}
        {res && 'err' in res && <Notice tone="error" title={t('The test failed.')}>{res.err}</Notice>}
      </div>
    </Card>
  )
}

// ── policy ─────────────────────────────────────────────────────────────────

type ListKind = 'write' | 'callers'

function ListEditor({ kind, label, hint, items, onAdd, onRemove, quick, placeholder, empty }: { kind: ListKind; label: string; hint: string; items: string[]; onAdd: (v: string) => void; onRemove: (v: string) => void; quick?: string[]; placeholder: string; empty: string }) {
  const { t } = useT()
  const [v, setV] = useState('')
  const [err, setErr] = useState<string | null>(null)
  function add(x: string) {
    const val = x.trim()
    if (!val) return setErr(t('Write a value first.'))
    if (/\s/.test(val) || val.length > 128) return setErr(t('No spaces, up to 128 characters.'))
    if (items.some((i) => i.toLowerCase() === val.toLowerCase())) return setErr(t('It is already in the list.'))
    setErr(null)
    setV('')
    onAdd(val)
  }
  return (
    <fieldset className="tg-list">
      <legend className="tg-legend">{label}</legend>
      <p className="muted small">{hint}</p>
      {items.length === 0 ? (
        <p className="tg-empty">{empty}</p>
      ) : (
        <ul className="tg-chips">
          {items.map((i) => (
            <li key={i} className={'tg-chip' + (kind === 'write' && isRisky(i) ? ' is-risky' : '')}>
              {kind === 'write' && isRisky(i) && <AlertTriangle aria-hidden />}
              <bdi dir="ltr">{i}</bdi>
              <IconButton icon={X} size="sm" label={t('Remove {v}', { v: i })} onClick={() => onRemove(i)} />
            </li>
          ))}
        </ul>
      )}
      <div className="tg-add-row">
        <Field label={t('Add a value')} error={err}>
          <TextInput ltr value={v} placeholder={placeholder} autoComplete="off" autoCapitalize="off" spellCheck={false} onChange={(e) => setV(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); add(v) } }} />
        </Field>
        <Button variant="secondary" icon={Plus} onClick={() => add(v)}>{t('Add')}</Button>
      </div>
      {quick && quick.filter((q) => !items.includes(q)).length > 0 && (
        <div className="tg-quick" role="group" aria-label={t('Quick add')}>
          {quick.filter((q) => !items.includes(q)).map((q) => (
            <button key={q} type="button" className="fchip" onClick={() => add(q)}><Plus aria-hidden /><bdi dir="ltr">{q}</bdi></button>
          ))}
        </div>
      )}
    </fieldset>
  )
}

const num = (s: string, max: number) => Math.min(max, Math.max(0, Math.floor(Number(s) || 0)))

function PolicyCard({ name }: { name: string }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const load = useLive(() => tgAccounts.policy(name), [name])
  const [draft, setDraft] = useState<TgPolicy | null>(null)
  const [base, setBase] = useState('')
  const [isDefault, setIsDefault] = useState(false)
  const [saving, setSaving] = useState(false)
  const [risky, setRisky] = useState<string | null>(null)

  useEffect(() => {
    if (load.data) {
      setDraft(load.data.policy)
      setBase(JSON.stringify(load.data.policy))
      setIsDefault(load.data.is_default)
    }
  }, [load.data])

  const dirty = !!draft && JSON.stringify(draft) !== base
  useEffect(() => {
    if (!dirty) return
    const on = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener('beforeunload', on)
    return () => window.removeEventListener('beforeunload', on)
  }, [dirty])

  if (load.loading || (!draft && !load.error))
    return (
      <Card as="section">
        <CardHeader title={t('Policy')} />
        <Skeleton.Form />
      </Card>
    )
  if (load.error || !draft)
    return (
      <Card as="section">
        <CardHeader title={t('Policy')} />
        <ErrorState error={load.error} onRetry={load.reload} />
      </Card>
    )

  const set = (p: Partial<TgPolicy>) => setDraft({ ...draft, ...p })
  const addWrite = (v: string) => (isRisky(v) ? setRisky(v) : set({ write_allow: [...draft.write_allow, v] }))
  const present = draft.write_allow.filter(isRisky)

  async function save() {
    if (!draft) return
    setSaving(true)
    try {
      const r = await tgAccounts.setPolicy(name, draft)
      setDraft(r.policy)
      setBase(JSON.stringify(r.policy))
      setIsDefault(false)
      toast('ok', t('Policy saved'))
    } catch (e) {
      fail(e)
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card as="section">
      <CardHeader title={<>{t('Policy')} {isDefault && <Badge tone="neutral">{t('Default')}</Badge>}</>} lead={t('Who may use this account, and where it may write. Reading chats is not restricted by this policy.')} />
      <div className="stack-sm">
        <ListEditor
          kind="write"
          label={t('May write to')}
          hint={t('Values: @username, a numeric id, +invitehash, me (Saved Messages), bots.')}
          items={draft.write_allow}
          onAdd={addWrite}
          onRemove={(v) => set({ write_allow: draft.write_allow.filter((x) => x !== v) })}
          quick={['me', 'bots']}
          placeholder="@username"
          empty={t('Nowhere. The account can only read.')}
        />
        {present.map((v) => (
          <Notice key={v} tone="warn" title={<>{t('Risk of')} <bdi dir="ltr">{v}</bdi></>}>
            {v === '*'
              ? t('With *, anyone on Telegram can be a recipient. Reading chats is not restricted, so a tricked agent could send private chats to anyone. Use it only for a short test.')
              : t('With bots, any bot can be a recipient. Reading chats is not restricted, so a tricked agent could send private chats to any bot.')}
          </Notice>
        ))}
        <ListEditor
          kind="callers"
          label={t('Services allowed to use it (callers)')}
          hint={t('Service ids. Empty means nobody.')}
          items={draft.callers}
          onAdd={(v) => set({ callers: [...draft.callers, v] })}
          onRemove={(v) => set({ callers: draft.callers.filter((x) => x !== v) })}
          placeholder="service-id"
          empty={t('No service may use this account.')}
        />
        <div className="tg-nums">
          <Field label={t('New recipients per day (at most)')} hint={t('0 to 1000. 0 uses the service default (10).')}>
            <TextInput ltr type="number" min={0} max={1000} inputMode="numeric" value={String(draft.max_new_recipients_per_day)} onChange={(e) => set({ max_new_recipients_per_day: num(e.target.value, 1000) })} />
          </Field>
          <Field label={t('Longest flood-wait to sit through (seconds)')} hint={t('0 to 600. 0 means 60. A longer wait asked by Telegram is refused instead.')}>
            <TextInput ltr type="number" min={0} max={600} inputMode="numeric" value={String(draft.flood_wait_cap_seconds)} onChange={(e) => set({ flood_wait_cap_seconds: num(e.target.value, 600) })} />
          </Field>
        </div>
        <div className="tg-save">
          {dirty && <StatusChip tone="warn" icon={Clock}>{t('Unsaved changes')}</StatusChip>}
          <Button variant="primary" icon={Check} loading={saving} disabled={!dirty} onClick={() => void save()}>{t('Save the policy')}</Button>
          {dirty && <Button variant="ghost" onClick={() => setDraft(JSON.parse(base) as TgPolicy)}>{t('Discard changes')}</Button>}
        </div>
      </div>
      <Confirm
        open={risky !== null}
        title={t('Allow writing to {v}?', { v: risky ?? '' })}
        consequence={risky === '*' ? t('Anyone on Telegram could receive messages from this account, and a tricked agent could leak private chats to them.') : t('Any bot could receive messages from this account, and a tricked agent could leak private chats to a bot.')}
        confirmLabel={t('Allow it')}
        onClose={() => setRisky(null)}
        onConfirm={() => {
          if (risky) set({ write_allow: [...draft.write_allow, risky] })
          setRisky(null)
        }}
      />
    </Card>
  )
}

// ── audit ──────────────────────────────────────────────────────────────────

function outcome(o: string, t: (k: string) => string): { label: string; tone: Tone; icon: typeof Check } {
  const m: Record<string, { label: string; tone: Tone; icon: typeof Check }> = {
    ok: { label: t('Succeeded'), tone: 'ok', icon: Check },
    policy_refused: { label: t('Refused by the policy'), tone: 'danger', icon: Ban },
    caller_not_allowed: { label: t('Caller not allowed'), tone: 'danger', icon: Ban },
    flood_wait: { label: t('Telegram limit'), tone: 'warn', icon: Clock },
    recipient_cap: { label: t('New-recipient limit'), tone: 'warn', icon: ShieldAlert },
    invalid_input: { label: t('Invalid input'), tone: 'neutral', icon: X },
    not_found: { label: t('Not found'), tone: 'neutral', icon: X },
    unsupported: { label: t('Not supported'), tone: 'neutral', icon: X },
    telegram_error: { label: t('Telegram error'), tone: 'danger', icon: X },
    timeout: { label: t('Timed out'), tone: 'warn', icon: Clock },
  }
  return m[o] ?? { label: o, tone: 'neutral', icon: CircleHelp }
}

function AuditCard({ name }: { name: string }) {
  const { t } = useT()
  const [trail, setTrail] = useState<number[]>([0]) // offsets visited; the last is the page shown
  const offset = trail[trail.length - 1] ?? 0
  const list = useLive(() => tgAccounts.audit(name, offset, AUDIT_PAGE), [name, offset])
  const rows = list.data?.entries ?? []
  const next = list.data?.next_offset ?? 0

  const columns: Column<TgAuditEntry>[] = [
    { key: 'time', header: t('Time'), primary: true, nowrap: true, cell: (e) => <DateText iso={e.time} style="datetime" /> },
    {
      key: 'outcome',
      header: t('Result'),
      status: true,
      cell: (e) => {
        const o = outcome(e.outcome, t)
        return <StatusChip tone={o.tone} icon={o.icon}>{o.label}</StatusChip>
      },
    },
    { key: 'tool', header: t('Tool'), cell: (e) => <code className="ltr" dir="ltr">{e.tool}</code> },
    { key: 'peer', header: t('Chat'), cell: (e) => (e.peer ? <bdi dir="ltr" className="tg-peer">{e.peer}</bdi> : <span className="muted">—</span>) },
    { key: 'who', header: t('Caller / operator'), cell: (e) => <bdi dir="ltr">{e.caller || (e.actor ? String(e.actor) : '—')}</bdi> },
    { key: 'ms', header: t('Duration'), hideOnCard: true, nowrap: true, cell: (e) => <span className="num">{t('{n} ms', { n: n(e.duration_ms) })}</span> },
  ]

  return (
    <Card as="section">
      <CardHeader title={t('Usage log')} lead={t('Message text is never recorded here, only what was done and the result.')} />
      {list.loading ? (
        <Skeleton.List rows={3} />
      ) : list.error ? (
        <ErrorState error={list.error} onRetry={list.reload} />
      ) : (
        <div className={list.refreshing ? 'is-refreshing' : undefined}>
          <DataTable
            caption={t('Usage log')}
            rows={rows}
            rowKey={(e) => e.time + e.tool + (e.peer ?? '') + String(e.message_id ?? '') + e.outcome}
            columns={columns}
            empty={<EmptyState icon={Clock} title={t('Nothing was done with this account yet')} />}
          />
          {(trail.length > 1 || next > 0) && (
            <div className="tg-pager">
              <Button variant="secondary" disabled={trail.length <= 1} onClick={() => setTrail((x) => x.slice(0, -1))}>{t('Newer')}</Button>
              <Button variant="secondary" disabled={!next} onClick={() => setTrail((x) => [...x, next])}>{t('Older')}</Button>
            </div>
          )}
        </div>
      )}
    </Card>
  )
}

// ── remove ─────────────────────────────────────────────────────────────────

function RemoveCard({ name }: { name: string }) {
  const { t } = useT()
  const toast = useToast()
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<{ text: string; offerLocal: boolean } | null>(null)
  const [local, setLocal] = useState(false)

  async function go() {
    setBusy(true)
    setErr(null)
    try {
      await tgAccounts.remove(name, name, local)
      toast('ok', t('Account {name} removed', { name }))
      setOpen(false)
      window.location.hash = '/admin/tg-accounts'
    } catch (e) {
      const r = e instanceof ApiError ? e.reason : ''
      if (r === 'in_use') setErr({ text: t('The account is being used right now. Try again in a moment.'), offerLocal: false })
      else if (r === 'account_busy') setErr({ text: t('Another process is holding this account (for example the tgagent terminal). Close it and try again.'), offerLocal: false })
      else if (r === 'logout_failed') setErr({ text: t('Logging out of Telegram failed. You can remove it locally and close the session yourself from Settings -> Devices.'), offerLocal: true })
      else if (r === 'account_not_found') {
        setOpen(false)
        window.location.hash = '/admin/tg-accounts'
      } else setErr({ text: t('Could not remove the account. Try again.'), offerLocal: false })
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card as="section" className="tg-danger">
      <CardHeader title={t('Remove the account')} lead={t('It is logged out of Telegram and its session is deleted. This cannot be undone.')} />
      <div>
        <Button variant="danger" icon={Trash2} onClick={() => { setErr(null); setLocal(false); setOpen(true) }}>{t('Remove the account…')}</Button>
      </div>
      <Confirm
        open={open}
        title={t('Remove {name}?', { name })}
        consequence={t('The account is logged out of Telegram and the saved session is deleted. Services using it stop working.')}
        confirmLabel={t('Remove the account')}
        busy={busy}
        typeToConfirm={name}
        onClose={() => setOpen(false)}
        onConfirm={() => void go()}
        body={
          <>
            {err && <Notice tone="error">{err.text}</Notice>}
            {err?.offerLocal && (
              <label className="wd-sure">
                <input type="checkbox" checked={local} onChange={(e) => setLocal(e.target.checked)} />
                <span>{t('Only remove it locally (do not log out of Telegram)')}</span>
              </label>
            )}
          </>
        }
      />
    </Card>
  )
}

