import { can } from '../access'
import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { AlertTriangle, Banknote, Bell, CheckCircle2, ChevronLeft, Clock3, CreditCard, ReceiptText, ServerCog, ShieldAlert, Wallet as WalletIcon, X, type LucideIcon } from 'lucide-react'
import type { Me } from '../api'
import { useAdminServers, useAdminStats, useAdminWithdrawals, useAdsStats, useBots, usePurchases, useWallet, refreshMoney } from '../data'
import { useT } from '../i18n'
import { Link, money, n, useMedia, useRoute } from '../lib'
import { termOf } from '../pages/customer'

// The bell: built only from lists the console already loads (shared cache,
// shared.ts). Customer facts are refreshed at most every 2 minutes and when a
// money page opens; operator counts keep the 60 s cadence the nav counts had.

export type Alert = { id: string; tone: 'danger' | 'warn' | 'info'; icon: LucideIcon; text: string; to: string }

const MONEY_ROUTES = ['/wallet', '/purchases', '/new', '/packages']
const DAY = 86_400_000

/** customerOnly: leave the operator queues out (the customer dashboard) */
export function useAlerts(me?: Me, customerOnly = false): { alerts: Alert[]; ready: boolean } {
  const { t, tn } = useT()
  const admin = !!me?.admin && !customerOnly
  const on = !!me
  const [bots] = useBots({ poll: 120_000, enabled: on })
  const [wallet] = useWallet({ poll: 120_000, enabled: on })
  const [purchases] = usePurchases({ poll: 120_000, enabled: on })
  const [stats] = useAdminStats({ poll: 60_000, enabled: admin && can(me, 'view') })
  const [wd] = useAdminWithdrawals({ poll: 60_000, enabled: admin && can(me, 'finance_view') })
  const [servers] = useAdminServers({ poll: 120_000, enabled: admin && can(me, 'servers') })
  const [ads] = useAdsStats({ poll: 120_000, enabled: admin && !!me?.ads && can(me, 'ads') })
  const route = useRoute()
  useEffect(() => {
    if (on && MONEY_ROUTES.includes(route)) refreshMoney()
  }, [route, on])

  const alerts = useMemo(() => {
    const out: Alert[] = []
    if (admin) {
      if (stats.state === 'ok') {
        const s = stats.data
        if (s.pending_topups > 0) out.push({ id: 'a-topups', tone: 'warn', icon: CreditCard, text: tn('One top-up request is waiting for a decision', '{n} top-up requests are waiting for a decision', s.pending_topups, { n: n(s.pending_topups) }), to: '/admin/topups?status=pending' })
        if (s.unhealthy > 0) out.push({ id: 'a-unhealthy', tone: 'danger', icon: AlertTriangle, text: tn('One customer bot is unhealthy', '{n} customer bots are unhealthy', s.unhealthy, { n: n(s.unhealthy) }), to: '/admin/instances?status=unhealthy' })
      }
      if (wd.state === 'ok' && wd.data.pending_count > 0) out.push({ id: 'a-wd', tone: 'warn', icon: Banknote, text: tn('One withdrawal is waiting to be paid', '{n} withdrawals are waiting to be paid', wd.data.pending_count, { n: n(wd.data.pending_count) }), to: '/admin/withdrawals' })
      if (ads.state === 'ok' && ads.data.held > 0) out.push({ id: 'a-held', tone: 'warn', icon: ShieldAlert, text: tn('One ad payout is on hold', '{n} ad payouts are on hold', ads.data.held, { n: n(ads.data.held) }), to: '/admin/ads/settlements?state=held' })
      if (servers.state === 'ok') {
        const now = Date.now()
        const draining = servers.data.filter((x) => x.draining).length
        const offline = servers.data.filter((x) => now - new Date(x.last_seen).getTime() > 90_000).length
        if (offline > 0) out.push({ id: 'a-offline', tone: 'danger', icon: ServerCog, text: tn('One server has stopped reporting', '{n} servers have stopped reporting', offline, { n: n(offline) }), to: '/admin/servers' })
        if (draining > 0) out.push({ id: 'a-drain', tone: 'warn', icon: ServerCog, text: tn('One server is draining', '{n} servers are draining', draining, { n: n(draining) }), to: '/admin/servers' })
      }
    }
    if (bots.state === 'ok') {
      const items = bots.data.items
      const bad = items.filter((b) => b.health === 'unhealthy' || b.health === 'stopped')
      if (bad.length === 1) out.push({ id: 'c-bad', tone: 'danger', icon: AlertTriangle, text: t('Your bot «{name}» is not responding', { name: bad[0]!.title || '@' + bad[0]!.username }), to: '/bots/' + encodeURIComponent(bad[0]!.id) })
      else if (bad.length > 1) out.push({ id: 'c-bad', tone: 'danger', icon: AlertTriangle, text: t('{n} of your bots are not responding', { n: n(bad.length) }), to: '/bots?filter=attention' })
      const botName = (b: (typeof items)[number]) => b.title || '@' + b.username
      const ended = items.filter((b) => ['grace', 'expired'].includes(termOf(b).phase))
      if (ended.length > 0 && ended.length <= 3) ended.forEach((b) => out.push({ id: 'c-ended-' + b.id, tone: 'danger', icon: Clock3, text: t('The term of your bot «{name}» is over: renew it to keep it running', { name: botName(b) }), to: '/bots/' + encodeURIComponent(b.id) }))
      else if (ended.length > 3) out.push({ id: 'c-ended', tone: 'danger', icon: Clock3, text: t('The term of {n} of your bots is over: renew them to keep them running', { n: n(ended.length) }), to: '/bots?filter=attention' })
      const soon = items.filter((b) => termOf(b).phase === 'soon')
      if (soon.length > 0 && soon.length <= 3) soon.forEach((b) => out.push({ id: 'c-soon-' + b.id, tone: 'warn', icon: Clock3, text: t('The term of your bot «{name}» ends in {n} days', { name: botName(b), n: n(termOf(b).days) }), to: '/bots/' + encodeURIComponent(b.id) }))
      else if (soon.length > 3) out.push({ id: 'c-soon', tone: 'warn', icon: Clock3, text: t('The term of {n} of your bots ends within 7 days', { n: n(soon.length) }), to: '/bots?filter=ending' })
      if (wallet.state === 'ok') {
        const bal = wallet.data.balance.spendable
        const need = soon.filter((b) => !b.cancelled && b.renewable && b.price?.asset === bal.asset && Number(b.price.minor) > Number(bal.minor))
        if (need.length > 0) {
          const total = need.reduce((s, b) => s + Number(b.price.minor), 0)
          out.push({ id: 'c-low', tone: 'warn', icon: WalletIcon, text: need.length === 1 ? t('Your balance does not cover the automatic renewal of «{name}» ({amount} needed)', { name: botName(need[0]!), amount: money(total, bal.asset) }) : t('Your balance does not cover the automatic renewal ({amount} needed)', { amount: money(total, bal.asset) }), to: '/wallet' })
        }
      }
    }
    if (purchases.state === 'ok') {
      const cut = Date.now() - 7 * DAY
      const failed = purchases.data.items.filter((p) => (p.state === 'failed' || p.state === 'refused') && new Date(p.created_at).getTime() > cut)
      if (failed.length > 0) out.push({ id: 'c-failed', tone: 'danger', icon: ReceiptText, text: tn('One purchase failed in the last 7 days', '{n} purchases failed in the last 7 days', failed.length, { n: n(failed.length) }), to: '/purchases' })
    }
    return out
  }, [admin, stats, wd, servers, ads, bots, wallet, purchases, t, tn])

  const ready = bots.state !== 'loading' || purchases.state !== 'loading'
  return { alerts, ready }
}

export function AlertBell({ alerts, ready }: { alerts: Alert[]; ready: boolean }) {
  const { t } = useT()
  const phone = useMedia('(max-width: 959px)')
  const [open, setOpen] = useState(false)
  const wrap = useRef<HTMLDivElement>(null)
  const btn = useRef<HTMLButtonElement>(null)
  const sheet = useRef<HTMLDialogElement>(null)
  const id = useId()
  const route = useRoute()
  useEffect(() => setOpen(false), [route])
  useEffect(() => {
    if (!open || phone) return
    const down = (e: MouseEvent) => {
      if (wrap.current && !wrap.current.contains(e.target as Node)) setOpen(false)
    }
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false)
        btn.current?.focus()
      }
    }
    document.addEventListener('mousedown', down)
    document.addEventListener('keydown', key)
    return () => {
      document.removeEventListener('mousedown', down)
      document.removeEventListener('keydown', key)
    }
  }, [open, phone])
  useEffect(() => {
    const d = sheet.current
    if (!d) return
    if (open && phone && !d.open) d.showModal()
    if ((!open || !phone) && d.open) d.close()
  }, [open, phone])
  const count = alerts.length
  const label = count > 0 ? t('Alerts: {n} need your attention', { n: n(count) }) : t('Alerts')
  const body = (
    <>
      <div className="cb-al-head">
        <span>{t('Alerts')}</span>
        {phone && <button type="button" className="btn btn-ghost btn-icon btn-sm" aria-label={t('Close')} onClick={() => setOpen(false)}><X aria-hidden /></button>}
      </div>
      {count === 0 ? (
        <div className="cb-al-ok" role="status">
          <span className="cb-al-ico t-ok">{ready ? <CheckCircle2 aria-hidden /> : <Bell aria-hidden />}</span>
          {ready ? t('Everything is in order') : t('Checking…')}
        </div>
      ) : (
        <ul className="cb-al-list">
          {alerts.map((a) => (
            <li key={a.id}>
              <Link to={a.to} className="cb-al-item" onClick={() => setOpen(false)}>
                <span className={'cb-al-ico t-' + a.tone}><a.icon aria-hidden /></span>
                <span className="cb-al-txt">{a.text}</span>
                <ChevronLeft className="cb-al-go flip-ltr" aria-hidden />
              </Link>
            </li>
          ))}
        </ul>
      )}
    </>
  )
  return (
    <div className="menu-wrap bell" ref={wrap}>
      <button ref={btn} type="button" className="btn btn-ghost btn-icon" aria-label={label} title={t('Alerts')} aria-haspopup="dialog" aria-expanded={open} aria-controls={id} onClick={() => setOpen((o) => !o)}>
        <Bell aria-hidden />
        {count > 0 && <span className="bell-dot" aria-hidden>{n(count)}</span>}
      </button>
      {!phone && open && <div id={id} className="cb-alerts" role="dialog" aria-label={t('Alerts')}>{body}</div>}
      {phone && (
        <dialog ref={sheet} id={id} className="cb-sheet" aria-label={t('Alerts')} onClose={() => setOpen(false)} onClick={(e) => { if (e.target === e.currentTarget) setOpen(false) }}>
          {open && body}
        </dialog>
      )}
    </div>
  )
}


/** the same rows as the bell, inline (customer dashboard «needs your attention») */
export function AlertCenterList({ me, customerOnly = true }: { me?: Me; customerOnly?: boolean }) {
  const { t } = useT()
  const { alerts, ready } = useAlerts(me, customerOnly)
  if (alerts.length === 0)
    return (
      <div className="cb-al-ok" role="status">
        <span className="cb-al-ico t-ok"><CheckCircle2 aria-hidden /></span>
        {ready ? t('Everything is in order') : t('Checking…')}
      </div>
    )
  return (
    <ul className="cb-al-list cb-al-inline">
      {alerts.map((a) => (
        <li key={a.id}>
          <Link to={a.to} className="cb-al-item">
            <span className={'cb-al-ico t-' + a.tone}><a.icon aria-hidden /></span>
            <span className="cb-al-txt">{a.text}</span>
            <ChevronLeft className="cb-al-go flip-ltr" aria-hidden />
          </Link>
        </li>
      ))}
    </ul>
  )
}
