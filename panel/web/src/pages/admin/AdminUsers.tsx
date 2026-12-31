import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ArrowDownLeft, ArrowUpRight, Download, Plus, UserRound, Users, Wallet } from 'lucide-react'
import { adminUsers, adminWithdrawals, ApiError, newIntent, type AdminUser, type AdminUserDetail, type Instance, type UserCredit } from '../../api'
import { can } from '../../access'
import { useMe } from '../../App'
import { useT } from '../../i18n'
import { describe, exactAmount, Link, n, toMinor, useLoad } from '../../lib'
import { Badge, Button, Card, CardHeader, CopyButton, DataTable, DateText, Dialog, EmptyState, ErrorState, Field, MoneyText, Notice, PageHeader, Pagination, SearchBox, Skeleton, Textarea, TextInput, useErrorText, useToast } from '../../ui'
import { ExpiryCell, HealthChip } from './Instances'
import { lastPage, useHashQuery, useLive, usePageSize } from './shared'
import { downloadCsv } from './p3-a-csv'
import { entryLabel } from '../../ledger'
import { UserPackages } from './PackagePlans'
import { UserNotes } from './access/UserNotes'
import '../../styles/pages/admin.css'
import '../../styles/pages/admin-users.css'

const usersPath = '/admin/users'
const telegramID = (user: string) => user.replace(/^user:/, '')
// The name first, then @username and the numeric id; a user recorded before
// names were kept has neither and stays the id alone.
const displayName = (u: { first_name?: string; last_name?: string }) => [u.first_name, u.last_name].filter(Boolean).join(' ')

export function AdminUsers() {
  const { t, tn } = useT()
  const me = useMe()
  const [query, setQuery] = useHashQuery()
  const q = query.get('q') ?? ''
  const pageSize = usePageSize()
  const page = Math.max(1, Math.trunc(Number(query.get('page'))) || 1)
  const list = useLive(() => adminUsers.list(q, pageSize, (page - 1) * pageSize), [q, page, pageSize])
  const total = list.data?.total ?? 0

  useEffect(() => {
    if (list.data && !list.data.items.length && page > 1) {
      const last = lastPage(total, pageSize)
      setQuery({ page: last === 1 ? null : String(last) }, true)
    }
  }, [list.data, page, pageSize, setQuery, total])

  const exportCsv = () => downloadCsv('users.csv', [t('Name'), t('Username'), t('Telegram ID'), t('First activity'), t('Last activity')], (list.data?.items ?? []).map((u) => [displayName(u), u.username ? '@' + u.username : '', telegramID(u.user), u.first_activity, u.last_activity]))

  return <>
    <PageHeader title={t('Users')} lead={t('Look up a Telegram ID to review the wallet and bots linked to an account.')} action={list.data ? <Badge tone="neutral">{tn('{n} user', '{n} users', total, { n: n(total) })}</Badge> : undefined} />
    <div className="admin-list p3-users">
      <DataTable<AdminUser>
        caption={t('Users')}
        rows={list.data?.items ?? []}
        pending={list.loading || list.refreshing}
        rowKey={(user) => user.user}
        href={(user) => usersPath + '/' + telegramID(user.user)}
        columns={[
          { key: 'id', primary: true, header: t('User'), cell: (user) => {
            const name = displayName(user)
            const sub = [user.username ? '@' + user.username : '', name ? telegramID(user.user) : ''].filter(Boolean).join(' · ')
            return (
              <span className="p3-uid">
                <span className="p3-avatar" aria-hidden><UserRound size={16} /></span>
                <span className="cell-bot">
                  {name ? <span>{name}</span> : <bdi className="mono">{telegramID(user.user)}</bdi>}
                  {sub && <span className="muted small" dir="ltr">{sub}</span>}
                </span>
              </span>
            )
          } },
          { key: 'first', header: t('First activity'), hideOnCard: true, cell: (user) => <DateText iso={user.first_activity} /> },
          { key: 'last', header: t('Last activity'), cell: (user) => <DateText iso={user.last_activity} style="relative" /> },
        ]}
        actionsAt="end"
        actions={!can(me, 'finance_decide') ? undefined : (user) => (
          <Link className="btn btn-ghost btn-icon btn-sm" to={usersPath + '/' + telegramID(user.user) + '?action=credit'} aria-label={t('Credit balance') + ' ' + telegramID(user.user)} title={t('Credit balance')}>
            <Plus aria-hidden />
          </Link>
        )}
        toolbar={<>
          <SearchBox value={q} label={t('Search users')} placeholder={t('Name, username or Telegram ID')} onSearch={(value) => setQuery({ q: value, page: null }, true)} />
          <Button variant="secondary" icon={Download} disabled={!list.data?.items.length} onClick={exportCsv}>{t('Export CSV')}</Button>
        </>}
        empty={list.error ? <ErrorState error={list.error} onRetry={list.reload} /> : <EmptyState icon={Users} title={t('No results')} action={q ? <Button variant="secondary" onClick={() => setQuery({ q: null, page: null }, true)}>{t('Clear search')}</Button> : undefined} />}
        footer={<Pagination page={page} pageSize={pageSize} total={total} onPage={(value) => setQuery({ page: String(value) })} />}
      />
    </div>
  </>
}

export function AdminUserPage({ id }: { id: string }) {
  const [detail, reload] = useLoad(() => adminUsers.detail(id), [id])
  const { t } = useT()
  const name = detail.state === 'ok' ? displayName(detail.data) : ''
  const sub = detail.state === 'ok' ? [detail.data.username ? '@' + detail.data.username : '', id].filter(Boolean).join(' · ') : ''
  return <>
    <PageHeader title={name || <><span>{t('User')}</span> <bdi className="mono">{id}</bdi></>} lead={name ? <bdi dir="ltr">{sub}</bdi> : undefined} back={{ to: usersPath, label: t('Users') }} />
    {detail.state === 'loading' && <Skeleton.Page />}
    {detail.state === 'error' && <ErrorState error={detail.error} onRetry={reload} />}
    {detail.state === 'ok' && <UserDetail id={id} detail={detail.data} reload={reload} />}
  </>
}

// The statement is an extra: when the wallet cannot answer the section is not drawn.
function UserStatement({ id }: { id: string }) {
  const { t } = useT()
  const [s] = useLoad(() => adminWithdrawals.statement(Number(id), 10), [id])
  if (s.state !== 'ok') return null
  const rows = s.data.entries ?? []
  return <Card>
    <CardHeader title={t('Statement')} lead={t('The latest wallet movements')} />
    {rows.length === 0 ? <p className="muted">{t('No transactions yet.')}</p> : (
      <ul className="p3-stmt">
        {rows.map((e) => {
          const out = e.amount.minor.startsWith('-')
          return <li key={e.seq}>
            <span className={'p3-stmt-ico ' + (out ? 'is-out' : 'is-in')} aria-hidden>{out ? <ArrowUpRight size={16} /> : <ArrowDownLeft size={16} />}</span>
            <span className="p3-stmt-text">
              <span>{entryLabel(e, t)}</span>
              <span className="muted small"><DateText iso={e.at} style="smart" /></span>
            </span>
            <strong className={out ? '' : 'is-in'}><MoneyText minor={e.amount.minor.replace(/^-/, '')} asset={e.amount.asset} /></strong>
          </li>
        })}
      </ul>
    )}
  </Card>
}

function UserDetail({ id, detail, reload }: { id: string; detail: AdminUserDetail; reload: () => void }) {
  const { t, tn } = useT()
  const me = useMe()
  const operator = me.telegram_id
  const mayCredit = can(me, 'finance_decide')
  const draftKey = `panel.manual-credit.${operator}.${id}`
  const [credit, setCredit] = useState(() => mayCredit && (readCredit(draftKey) !== null || new URLSearchParams(location.hash.split('?')[1]).get('action') === 'credit'))
  const closeCredit = () => {
    setCredit(false)
    if (new URLSearchParams(location.hash.split('?')[1]).get('action') === 'credit') {
      history.replaceState(history.state, '', '#' + usersPath + '/' + id)
    }
  }
  const [bot, setBot] = useState<Instance | null>(null)
  const balances = detail.balance ? (detail.balance.per_asset?.length ? detail.balance.per_asset : [{ asset: 'TON', minor: '0' }]) : []

  return <div className="stack">
    <section className="hero p3-user-hero">
      <div className="p3-user-bal">
        <span className="hero-label"><Wallet aria-hidden />{t('Wallet balance')}</span>
        {detail.balance ? <div className="p3-user-amounts">{balances.map(({ asset, minor }, k) => <div key={asset} className={k === 0 ? 'hero-bal' : 'p3-user-extra'}><MoneyText asset={asset} minor={minor} /></div>)}</div>
          : <div className="hero-sub">{t('Wallet balance is unavailable')}</div>}
        {mayCredit && <Button className="btn-hero" icon={Plus} onClick={() => setCredit(true)}>{t('Credit balance')}</Button>}
      </div>
      <dl className="p3-user-facts">
        {displayName(detail) && <div><dt>{t('Name')}</dt><dd>{displayName(detail)}</dd></div>}
        {detail.username && <div><dt>{t('Username')}</dt><dd><bdi dir="ltr">@{detail.username}</bdi> <CopyButton value={'@' + detail.username} label={t('Copy username')} /></dd></div>}
        <div><dt>{t('Telegram ID')}</dt><dd><bdi className="mono">{id}</bdi> <CopyButton value={id} label={t('Copy user id')} /></dd></div>
        <div><dt>{t('First activity')}</dt><dd><DateText iso={detail.first_activity} /></dd></div>
        <div><dt>{t('Last activity')}</dt><dd><DateText iso={detail.last_activity} style="relative" /></dd></div>
        <div><dt>{t('Users’ bots')}</dt><dd>{n(detail.instances.total ?? detail.instances.items.length)}</dd></div>
      </dl>
    </section>
    <div className="p3-user-cols">
      <Card flush className="p3-user-bots">
        <div className="p3-pad"><CardHeader title={t('Users’ bots')} lead={tn('{n} bot', '{n} bots', detail.instances.total ?? detail.instances.items.length, { n: n(detail.instances.total ?? detail.instances.items.length) })} /></div>
        <DataTable<Instance>
          caption={t('Users’ bots')}
          rows={detail.instances.items}
          rowKey={(item) => item.id}
          columns={[
            { key: 'bot', primary: true, header: t('Bot'), cell: (item) => <span className="cell-bot"><span>{item.title || (item.username ? '@' + item.username : item.id)}</span>{item.title && item.username && <span className="muted small" dir="ltr">@{item.username}</span>}</span> },
            { key: 'health', status: true, header: t('Health'), cell: (item) => <HealthChip h={item.health} /> },
            { key: 'plan', header: t('Plan'), cell: (item) => item.plan_title },
            { key: 'subscription', header: t('Term'), cell: (item) => <ExpiryCell i={item} /> },
          ]}
          actions={detail.can_open_panel && String(operator) !== id ? (item) => (
            <Button size="sm" variant="secondary" disabled={item.health !== 'healthy'} onClick={() => setBot(item)}>
              {t('Open read-only panel')}
            </Button>
          ) : undefined}
          empty={<EmptyState title={t('No bots have been rented yet')} />}
        />
      </Card>
      <div className="stack">
        <UserNotes id={id} />
        <UserPackages user={id} />
        {can(me, 'finance_view') && <UserStatement id={id} />}
      </div>
    </div>
    {credit && <CreditDialog id={id} draftKey={draftKey} onClose={closeCredit} onDone={() => { closeCredit(); reload() }} />}
    {bot && <PanelDialog id={id} bot={bot} onClose={() => setBot(null)} />}
  </div>
}

function readCredit(draftKey: string): UserCredit | null {
  try {
    return JSON.parse(sessionStorage.getItem(draftKey) ?? 'null')
  } catch {
    return null
  }
}

function persistCredit(draftKey: string, credit: UserCredit | null) {
  try {
    if (credit) sessionStorage.setItem(draftKey, JSON.stringify(credit))
    else sessionStorage.removeItem(draftKey)
  } catch {
    // The intent is still available in this dialog.
  }
}

function CreditDialog({ id, draftKey, onClose, onDone }: { id: string; draftKey: string; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const errorText = useErrorText()
  const [pending, setPending] = useState(() => readCredit(draftKey))
  const [amount, setAmount] = useState(pending?.amount_ton ?? '')
  const [reason, setReason] = useState(pending?.reason ?? '')
  const [busy, setBusy] = useState(false)
  const sending = useRef(false)
  const [amountError, setAmountError] = useState('')
  const [requestError, setRequestError] = useState('')

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (sending.current) return
    const minor = amount.includes(',') ? null : toMinor(amount)
    if (minor === null) {
      setAmountError(t('Enter a positive TON amount with up to 9 decimal places.'))
      return
    }
    const request = pending ?? { amount_ton: exactAmount(minor), reason: reason.trim(), key: newIntent().padEnd(16, '_') }
    if (!request.reason) return
    setRequestError('')
    sending.current = true
    setBusy(true)
    setPending(request)
    persistCredit(draftKey, request)
    try {
      await adminUsers.credit(id, request)
      persistCredit(draftKey, null)
      toast('ok', t('Balance credited'))
      onDone()
    } catch (error) {
      if (error instanceof ApiError && (error.status === 400 || error.status === 404 || error.status === 409)) {
        persistCredit(draftKey, null)
        setPending(null)
      }
      setRequestError(errorText(describe(error)))
    } finally {
      sending.current = false
      setBusy(false)
    }
  }

  return <Dialog open onClose={onClose} title={t('Credit balance')} actions={<>
    <Button variant="secondary" disabled={busy} onClick={onClose}>{t('Close')}</Button>
    <Button loading={busy} type="submit" form="admin-credit-form">{t(pending && !busy ? 'Retry credit' : 'Confirm credit')}</Button>
  </>}>
    <p>{t('Credit the wallet of Telegram user {id} from the platform treasury.', { id })}</p>
    {pending && !busy && <Notice tone="warn">{t('The credit outcome is pending. Retry this same request to avoid a duplicate.')}</Notice>}
    {requestError && <Notice tone="error">{requestError}</Notice>}
    <form id="admin-credit-form" className="stack-sm" onSubmit={(event) => void submit(event)}>
      <Field label={t('Amount (TON)')} error={amountError} required>
        <TextInput ltr inputMode="decimal" maxLength={24} required value={amount} readOnly={!!pending} onChange={(event) => { setAmount(event.target.value); setAmountError('') }} />
      </Field>
      <Field label={t('Audit reason')} required>
        <Textarea required maxLength={500} value={reason} readOnly={!!pending} onChange={(event) => setReason(event.target.value)} />
      </Field>
    </form>
  </Dialog>
}

function PanelDialog({ id, bot, onClose }: { id: string; bot: Instance; onClose: () => void }) {
  const { t } = useT()
  const errorText = useErrorText()
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [requestError, setRequestError] = useState('')

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (busy || !reason.trim()) return
    setRequestError('')
    setBusy(true)
    try {
      const result = await adminUsers.openPanel(id, bot.id, reason.trim())
      window.location.assign(result.panel)
    } catch (error) {
      setRequestError(errorText(describe(error)))
      setBusy(false)
    }
  }

  return <Dialog open onClose={onClose} title={t('Open read-only panel')} actions={<>
    <Button variant="secondary" disabled={busy} onClick={onClose}>{t('Cancel')}</Button>
    <Button loading={busy} type="submit" form="admin-panel-form">{t('Authorize and open')}</Button>
  </>}>
    <p>{t('Access to {bot} is recorded and expires after 10 minutes.', { bot: bot.title || bot.username || bot.id })}</p>
    {requestError && <Notice tone="error">{requestError}</Notice>}
    <form id="admin-panel-form" onSubmit={(event) => void submit(event)}>
      <Field label={t('Audit reason')} required>
        <Textarea data-initial required maxLength={500} value={reason} onChange={(event) => setReason(event.target.value)} />
      </Field>
    </form>
  </Dialog>
}
