import { Fragment, useEffect, useRef, useState, type FormEvent } from 'react'
import { ArrowLeft, Plus, UserRound, Users } from 'lucide-react'
import { adminUsers, ApiError, newIntent, type AdminUser, type AdminUserDetail, type Instance, type UserCredit } from '../../api'
import { useMe } from '../../App'
import { useT } from '../../i18n'
import { describe, exactAmount, Link, n, toMinor, useLoad } from '../../lib'
import { Button, DataTable, DateText, Dialog, EmptyState, ErrorState, Field, MoneyText, Notice, PageHeader, Pagination, SearchBox, Skeleton, Textarea, TextInput, useErrorText, useToast } from '../../ui'
import { ExpiryCell, HealthChip } from './Instances'
import { lastPage, useHashQuery, useLive, usePageSize, UserId } from './shared'
import '../../styles/pages/admin.css'
import '../../styles/pages/admin-users.css'

const usersPath = '/admin/users'
const telegramID = (user: string) => user.replace(/^user:/, '')

export function AdminUsers() {
  const { t } = useT()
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

  return <section className="users-directory" aria-labelledby="users-directory-title">
    <header className="users-hero">
      <div>
        <h1 id="users-directory-title">{t('Customer directory')}</h1>
        <p>{t('Look up a Telegram ID to review the wallet and bots linked to an account.')}</p>
      </div>
      {list.data && (
        <div className="users-total" role="status">
          <Users size={17} aria-hidden />
          {t('Users found: {n}', { n: n(total) })}
        </div>
      )}
    </header>
    <DataTable<AdminUser>
        caption={t('Users')}
        rows={list.data?.items ?? []}
        pending={list.loading || list.refreshing}
        rowKey={(user) => user.user}
        columns={[
          { key: 'id', primary: true, header: t('Telegram ID'), cell: (user) => (
            <div className="users-identity">
              <span className="users-avatar"><UserRound size={17} aria-hidden /></span>
              <bdi className="mono">{telegramID(user.user)}</bdi>
            </div>
          ) },
          { key: 'first', header: t('First activity'), cell: (user) => <DateText iso={user.first_activity} /> },
          { key: 'last', header: t('Last activity'), cell: (user) => <DateText iso={user.last_activity} /> },
        ]}
        actions={(user) => (
          <div className="users-row-actions">
            <Link className="btn btn-ghost users-open" to={usersPath + '/' + telegramID(user.user)}>
              <ArrowLeft size={16} aria-hidden />{t('View account')}
            </Link>
            <Link className="btn btn-secondary users-credit" to={usersPath + '/' + telegramID(user.user) + '?action=credit'}>
              <Plus size={16} aria-hidden />{t('Credit balance')}
            </Link>
          </div>
        )}
        toolbar={<>
          <SearchBox value={q} label={t('Search users')} placeholder={t('Telegram ID')} onSearch={(value) => setQuery({ q: value, page: null }, true)} />
        </>}
        empty={list.error ? <ErrorState error={list.error} onRetry={list.reload} /> : <EmptyState icon={Users} title={t('No results')} action={q ? <Button variant="secondary" onClick={() => setQuery({ q: null, page: null }, true)}>{t('Clear search')}</Button> : undefined} />}
        footer={<Pagination page={page} pageSize={pageSize} total={total} onPage={(value) => setQuery({ page: String(value) })} />}
    />
  </section>
}

export function AdminUserPage({ id }: { id: string }) {
  const [detail, reload] = useLoad(() => adminUsers.detail(id), [id])
  const { t } = useT()
  return <>
    <PageHeader title={<><span>{t('User')}</span> <bdi>{id}</bdi></>} back={{ to: usersPath, label: t('Users') }} />
    {detail.state === 'loading' && <Skeleton.Page />}
    {detail.state === 'error' && <ErrorState error={detail.error} onRetry={reload} />}
    {detail.state === 'ok' && <UserDetail id={id} detail={detail.data} reload={reload} />}
  </>
}

function UserDetail({ id, detail, reload }: { id: string; detail: AdminUserDetail; reload: () => void }) {
  const { t } = useT()
  const operator = useMe().telegram_id
  const draftKey = `panel.manual-credit.${operator}.${id}`
  const [credit, setCredit] = useState(() => readCredit(draftKey) !== null || new URLSearchParams(location.hash.split('?')[1]).get('action') === 'credit')
  const closeCredit = () => {
    setCredit(false)
    if (new URLSearchParams(location.hash.split('?')[1]).get('action') === 'credit') {
      history.replaceState(history.state, '', '#' + usersPath + '/' + id)
    }
  }
  const [bot, setBot] = useState<Instance | null>(null)

  return <div className="stack">
    <section className="card">
      <div className="card-head">
        <h2>{t('Wallet balance')}</h2>
        <Button onClick={() => setCredit(true)}>{t('Credit balance')}</Button>
      </div>
      <dl className="kv">
        {detail.balance ? (detail.balance.per_asset?.length ? detail.balance.per_asset : [{ asset: 'TON', minor: '0' }]).map(({ asset, minor }) => (
          <Fragment key={asset}>
            <dt>{asset}</dt><dd><MoneyText asset={asset} minor={minor} /></dd>
          </Fragment>
        )) : <><dt>{t('Balance')}</dt><dd>{t('Wallet balance is unavailable')}</dd></>}
        <dt>{t('Telegram ID')}</dt><dd><UserId id={detail.user} /></dd>
        <dt>{t('First activity')}</dt><dd><DateText iso={detail.first_activity} /></dd>
        <dt>{t('Last activity')}</dt><dd><DateText iso={detail.last_activity} /></dd>
      </dl>
    </section>
    <section className="admin-actions-below">
      <h2>{t('Users’ bots')}</h2>
      <DataTable<Instance>
        caption={t('Users’ bots')}
        rows={detail.instances.items}
        rowKey={(item) => item.id}
        columns={[
          { key: 'bot', primary: true, header: t('Bot'), cell: (item) => item.title || (item.username ? '@' + item.username : item.id) },
          { key: 'health', status: true, header: t('Health'), cell: (item) => <HealthChip h={item.health} /> },
          { key: 'plan', header: t('Plan'), cell: (item) => item.plan_title },
          { key: 'subscription', header: t('Subscription'), cell: (item) => <ExpiryCell i={item} /> },
        ]}
        actions={detail.can_open_panel && String(operator) !== id ? (item) => (
          <Button size="sm" variant="secondary" disabled={item.health !== 'healthy'} onClick={() => setBot(item)}>
            {t('Open read-only panel')}
          </Button>
        ) : undefined}
        empty={<EmptyState title={t('No bots have been rented yet')} />}
      />
    </section>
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
