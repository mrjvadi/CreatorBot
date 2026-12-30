import { useEffect, useRef, useState } from 'react'
import { Check, Hourglass, Plus, Smartphone, UserX, Wifi, WifiOff } from 'lucide-react'
import { tgAccounts, type TgAccount } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { Button, DataTable, DateText, EmptyState, ErrorState, PageHeader, Skeleton, StatusChip, useToast, type Column } from '../../ui'
import { useLive } from './shared'
import { AddAccountDialog } from './TgAddDialog'
import '../../styles/pages/admin.css'
import '../../styles/pages/tg-accounts.css'

// Owner-only list of Telegram user accounts
// (design-system/.../pages/operator-tg-accounts.md §2.2).

export const TG_OFF = 'telegram accounts are not available'

// useNow ticks once a second while `active`, so a flood-wait countdown moves.
export function useNow(active: boolean): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!active) return
    setNow(Date.now())
    const id = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(id)
  }, [active])
  return now
}

export function leftText(sec: number, t: (k: string, p?: Record<string, string | number>) => string): string {
  if (sec >= 3600) return t('{h} h {m} min', { h: n(Math.floor(sec / 3600)), m: n(Math.floor((sec % 3600) / 60)) })
  if (sec >= 60) return t('{m} min {s} sec', { m: n(Math.floor(sec / 60)), s: n(sec % 60) })
  return t('{s} sec', { s: n(sec) })
}

// floodLeft: seconds of FLOOD_WAIT still to run, 0 when none.
export function floodLeft(a: TgAccount, now: number): number {
  if (!a.flood_until) return 0
  const end = new Date(a.flood_until).getTime()
  return isNaN(end) ? 0 : Math.max(0, Math.ceil((end - now) / 1000))
}

// The status is a word with an icon, never a colour alone. «Disconnected» is
// normal for a logged-in account: connections are made when needed.
export function TgStatus({ a }: { a: TgAccount }) {
  const { t } = useT()
  if (a.login_in_progress) return <StatusChip tone="info" icon={Hourglass}>{t('Logging in')}</StatusChip>
  if (!a.logged_in) return <StatusChip tone="warn" icon={UserX}>{t('Not logged in')}</StatusChip>
  if (a.connected) return <StatusChip tone="ok" icon={Wifi}>{t('Connected')}</StatusChip>
  return <StatusChip tone="neutral" icon={WifiOff}>{t('Disconnected')}</StatusChip>
}

export function FullAccessNote() {
  const { t } = useT()
  return <p className="tg-note muted small">{t('These accounts give full access to Telegram as that person. For automation, a separate account is advisable, not your main one.')}</p>
}

export function AdminTgAccountsPage() {
  const { t, tn } = useT()
  const toast = useToast()
  const list = useLive(() => tgAccounts.list(), [], 30_000)
  const [adding, setAdding] = useState(false)
  const opener = useRef<HTMLButtonElement>(null)
  const accounts = list.data?.accounts ?? []
  const now = useNow(accounts.some((a) => !!a.flood_until))

  const add = (
    <Button ref={opener} variant="primary" icon={Plus} onClick={() => setAdding(true)}>
      {t('Add account')}
    </Button>
  )
  const head = (
    <>
      <PageHeader title={t('Telegram accounts')} lead={t('Telegram user accounts the platform and its agents work through.')} action={list.data && accounts.length > 0 ? add : undefined} />
      <FullAccessNote />
    </>
  )

  if (list.loading)
    return (
      <>
        {head}
        <Skeleton.List rows={3} />
      </>
    )
  if (list.error === TG_OFF)
    return (
      <>
        {head}
        <EmptyState icon={Smartphone} title={t('This feature is switched off')}>
          {t('Set TG_ACCOUNTS_OWNERS on the panel and start the tgagentd service to turn it on.')}
        </EmptyState>
      </>
    )
  if (list.error || !list.data)
    return (
      <>
        {head}
        <ErrorState error={list.error} onRetry={list.reload} />
      </>
    )

  const columns: Column<TgAccount>[] = [
    { key: 'name', header: t('Name'), primary: true, cell: (a) => <code className="ltr" dir="ltr">{a.name}</code> },
    {
      key: 'status',
      header: t('Status'),
      status: true,
      cell: (a) => {
        const left = floodLeft(a, now)
        return (
          <span className="tg-status">
            <TgStatus a={a} />
            {left > 0 && <span className="tg-flood">{t('Telegram limit: {left} left', { left: leftText(left, t) })}</span>}
          </span>
        )
      },
    },
    {
      key: 'who',
      header: t('Telegram profile'),
      cell: (a) =>
        a.display || a.username ? (
          <span className="tg-who">
            {a.display && <span>{a.display}</span>}
            {a.username && <bdi dir="ltr" className="muted">@{a.username}</bdi>}
          </span>
        ) : (
          <span className="muted">—</span>
        ),
    },
    { key: 'used', header: t('Last used'), cell: (a) => (a.last_used ? <DateText iso={a.last_used} style="relative" /> : <span className="muted">{t('Never used')}</span>) },
    { key: 'callers', header: t('Services allowed'), cell: (a) => (a.callers.length ? <span>{tn('{n} service may use it', '{n} services may use it', a.callers.length, { n: n(a.callers.length) })}</span> : <span className="muted">{t('No service may use it')}</span>) },
    { key: 'proxy', header: t('Proxy'), hideOnCard: true, cell: (a) => (a.proxy_set ? <span className="tg-yes"><Check aria-hidden />{t('Set')}</span> : <span className="muted">{t('No')}</span>) },
  ]

  return (
    <>
      {head}
      {list.data.accounts.length === 0 && (
        <EmptyState icon={Smartphone} title={t('No account yet')} action={add}>
          {t('A Telegram account (not a bot) that the platform can use for you: read channels, send messages, test the bots you build. Each account has its own policy, and no service may use it until you allow it.')}
        </EmptyState>
      )}
      {accounts.length > 0 && (
        <div className={'admin-list' + (list.refreshing ? ' is-refreshing' : '')}>
          <DataTable caption={t('Telegram accounts')} rows={accounts} rowKey={(a) => a.name} columns={columns} href={(a) => '/admin/tg-accounts/' + a.name} />
          <p className="muted small">{t('A logged-in account shows «Disconnected» while idle; the connection is made when something needs it.')}</p>
        </div>
      )}
      {adding && (
        <AddAccountDialog
          onClose={() => {
            setAdding(false)
            window.setTimeout(() => opener.current?.focus(), 0)
          }}
          onDone={(name, open) => {
            setAdding(false)
            list.reload()
            toast('ok', t('Account {name} added', { name }))
            if (open) window.location.hash = '/admin/tg-accounts/' + name
          }}
        />
      )}
    </>
  )
}
