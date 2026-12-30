import { useCallback, useEffect, useState } from 'react'
import { Ban, Check, Plug, Smartphone, CircleHelp, Clock, Plus, ShieldAlert, Tag, Trash2, X, Zap } from 'lucide-react'
import { ApiError, tgAccounts, tgTags, type TgAccountDetail, type TgAuditEntry, type TgPolicy, type TgPolicyReply, type TgTag, type TgTest } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { Badge, Button, Card, CardHeader, Confirm, DataTable, DateText, EmptyState, ErrorState, IconButton, LinkButton, Notice, PageHeader, Select, Skeleton, StatusChip, Tabs, useToast, type Column, type Tone } from '../../ui'
import { useFail, useHashQuery, useLive } from './shared'
import { floodLeft, FullAccessNote, leftText, TgStatus, useNow } from './TgAccounts'
import { TagChips } from './TgTagBits'
import { Inherited, PolicyFields } from './TgPolicyEditor'
import '../../styles/pages/admin.css'
import '../../styles/pages/tg-accounts.css'

// One Telegram account: status and test, policy, audit, remove
// (design-system/.../pages/operator-tg-accounts.md §2.4).

const AUDIT_PAGE = 50
type Loaded = { s: 'loading' } | { s: 'ok'; d: TgAccountDetail } | { s: 'gone' } | { s: 'error'; msg: string }

export function AdminTgAccountPage({ name }: { name: string }) {
  const { t } = useT()
  const [st, setSt] = useState<Loaded>({ s: 'loading' })
  const [rev, setRev] = useState(0)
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
  return <AccountView d={st.d} name={name} back={back} rev={rev} onChanged={() => { load(); setRev((x) => x + 1) }} />
}

function AccountView({ d, name, back, rev, onChanged }: { d: TgAccountDetail; name: string; back: { to: string; label: string }; rev: number; onChanged: () => void }) {
  const { t, tn } = useT()
  const [qs, setQs] = useHashQuery()
  const a = d.account
  const tab = ['status', 'tags', 'policy', 'access'].includes(qs.get('tab') ?? '') ? (qs.get('tab') as string) : 'status'
  const now = useNow(!!a.flood_until)
  const left = floodLeft(a, now)
  const items = [
    { id: 'status', label: t('Status') },
    { id: 'tags', label: <>{t('Tags')} {(a.tags?.length ?? 0) > 0 && <span className="tab-n num">{n(a.tags?.length ?? 0)}</span>}</> },
    { id: 'policy', label: t('Policy') },
    { id: 'access', label: t('Access') },
  ]
  return (
    <>
      <PageHeader title={<bdi dir="ltr">{a.display || a.name}</bdi>} lead={a.username ? <bdi dir="ltr">@{a.username}</bdi> : undefined} back={back} action={<TgStatus a={a} />} />
      <section className="card tga-hero" aria-label={t('Account summary')}>
        <span className="tga-avatar is-lg" aria-hidden><Smartphone /></span>
        <dl className="tga-facts">
          <div><dt>{t('Name')}</dt><dd><code className="ltr" dir="ltr">{a.name}</code></dd></div>
          <div><dt>{t('Last used')}</dt><dd>{a.last_used ? <DateText iso={a.last_used} style="relative" /> : t('Never')}</dd></div>
          <div><dt>{t('Services')}</dt><dd>{a.callers.length ? tn('{n} service may use it', '{n} services may use it', a.callers.length, { n: n(a.callers.length) }) : t('No service may use it')}</dd></div>
          {left > 0 && <div><dt>{t('Telegram limit')}</dt><dd className="tg-flood">{leftText(left, t)}</dd></div>}
        </dl>
        {(a.tags?.length ?? 0) > 0 && <TagChips tags={a.tags} max={6} />}
      </section>
      <Tabs label={t('Account sections')} value={tab} onChange={(id) => setQs({ tab: id === 'status' ? null : id }, true)} items={items} />
      <div className="tg-page">
        <div hidden={tab !== 'status'} className="tg-pane">
          <FullAccessNote />
          <StatusCard d={d} />
          <RemoveCard name={name} />
        </div>
        <div hidden={tab !== 'tags'} className="tg-pane"><TagsCard name={name} current={a.tags ?? []} onChanged={onChanged} /></div>
        <div hidden={tab !== 'policy'} className="tg-pane"><PolicyCard name={name} rev={rev} /></div>
        <div hidden={tab !== 'access'} className="tg-pane">
          <Card as="section">
            <CardHeader title={t('Who may use this account')} lead={t('Services listed here can act through the account, within the policy.')} />
            {a.callers.length ? <ul className="tg-chips">{a.callers.map((c) => <li key={c} className="tga-caller"><Plug aria-hidden /><bdi dir="ltr">{c}</bdi></li>)}</ul> : <p className="tg-empty">{t('No service may use it')}</p>}
          </Card>
          <AuditCard name={name} />
        </div>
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

function PolicyCard({ name, rev }: { name: string; rev: number }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const load = useLive(() => tgAccounts.policy(name), [name, rev])
  const [draft, setDraft] = useState<TgPolicy | null>(null)
  const [base, setBase] = useState('')
  const [isDefault, setIsDefault] = useState(false)
  const [saving, setSaving] = useState(false)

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

  async function save() {
    if (!draft) return
    setSaving(true)
    try {
      const r = await tgAccounts.setPolicy(name, draft)
      setDraft(r.policy)
      setBase(JSON.stringify(r.policy))
      setIsDefault(false)
      toast('ok', t('Policy saved'))
      load.reload()
    } catch (e) {
      fail(e)
    } finally {
      setSaving(false)
    }
  }

  const reply: TgPolicyReply | null = load.data
  return (
    <Card as="section">
      <CardHeader title={<>{t('Policy')} {isDefault && <Badge tone="neutral">{t('Default')}</Badge>}</>} lead={t('Who may use this account, and where it may write. Reading chats is not restricted by this policy.')} />
      <div className="stack-sm">
        {reply && (reply.tags?.length ?? 0) > 0 && <p className="tg-own-note">{t('Below is the account’s own policy; this is what you edit here.')}</p>}
        <PolicyFields draft={draft} onChange={setDraft} mode="account" disabled={saving} />
        <div className="tg-save">
          {dirty && <StatusChip tone="warn" icon={Clock}>{t('Unsaved changes')}</StatusChip>}
          <Button variant="primary" icon={Check} loading={saving} disabled={!dirty} onClick={() => void save()}>{t('Save the policy')}</Button>
          {dirty && <Button variant="ghost" onClick={() => setDraft(JSON.parse(base) as TgPolicy)}>{t('Discard changes')}</Button>}
        </div>
        {reply && <Inherited reply={reply} />}
      </div>
    </Card>
  )
}

// ── tags ───────────────────────────────────────────────────────────────────

function TagsCard({ name, current, onChanged }: { name: string; current: { id: string; name: string }[]; onChanged: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const all = useLive(() => tgTags.list(), [])
  const [pick, setPick] = useState('')
  const [busy, setBusy] = useState(false)
  const tags: TgTag[] = all.data?.tags ?? []
  const free = tags.filter((x) => !current.some((c) => c.id === x.id))

  async function change(add: string[], remove: string[]) {
    setBusy(true)
    try {
      await tgTags.accounts([name], add, remove)
      setPick('')
      onChanged()
      all.reload()
    } catch (e) {
      if (e instanceof ApiError && e.reason === 'too_many_tags') toast('error', t('An account can have at most 16 tags.'))
      else fail(e)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card as="section">
      <CardHeader title={t('Tags')} lead={t('An account gets the policy of each of its tags, as it is now and later.')} />
      <div className="stack-sm">
        {current.length === 0 ? (
          <p className="tg-empty">{t('This account has no tag.')}</p>
        ) : (
          <ul className="tg-chips">
            {current.map((c) => (
              <li key={c.id} className="tg-chip tg-tagchip">
                <Tag aria-hidden />
                <a href={'#/admin/tg-tags/' + c.id}>{c.name}</a>
                <IconButton icon={X} size="sm" label={t('Remove the tag {name}', { name: c.name })} disabled={busy} onClick={() => void change([], [c.id])} />
              </li>
            ))}
          </ul>
        )}
        {all.loading ? null : all.error ? (
          <ErrorState error={all.error} onRetry={all.reload} />
        ) : free.length > 0 ? (
          <div className="tg-add-row">
            <label className="field">
              <span className="field-label">{t('Add a tag')}</span>
              <Select value={pick} onChange={(e) => setPick(e.target.value)}>
                <option value="">{t('Choose a tag')}</option>
                {free.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
              </Select>
            </label>
            <Button variant="secondary" icon={Plus} loading={busy} disabled={!pick} onClick={() => void change([pick], [])}>{t('Add')}</Button>
          </div>
        ) : tags.length === 0 ? (
          <div><LinkButton to="/admin/tg-tags/new" variant="secondary" icon={Plus}>{t('Create a tag')}</LinkButton></div>
        ) : null}
        <p className="muted small">{t('Removing a tag takes its permissions away; the account does not leave the groups it joined.')}</p>
      </div>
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

