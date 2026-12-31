import nilLogo from "./nil.svg?inline"
import { can, canOpen } from './access'
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { KeyRound, Activity, ArrowDownToLine, BarChart3, FileCheck, HandCoins, Scale, Banknote, Boxes, Bot as BotIcon, Check, ChevronDown, CreditCard, EllipsisVertical, LayoutGrid, Library, LogOut, Menu, Moon, PanelLeftClose, Sun, Megaphone, PackageCheck, Radio, Plus, Receipt, Search, RadioTower, ServerCog, Sparkles, ShieldCheck, Smartphone, User, Users, Wallet as WalletIcon, WifiOff, X, type LucideIcon, History, UserCog, MessageCircle } from 'lucide-react'
import type { Me } from './api'
import { AnimatePresence } from 'motion/react'
import { m, PageMotion } from '@kit/components/motion'
import { Separator } from './components/ui/separator'
import { LANGS, useT } from './i18n'
import { Link, logout, n as fmtNum, useRoute } from './lib'
import { useTheme, type ThemeMode } from './ui'
import { useAdminStats, useAdminWithdrawals } from './data'
import { AlertBell, useAlerts } from './components/AlertCenter'
import { CommandPalette, rememberPage, type PalettePage } from './components/CommandPalette'

// The frame of the console. ONE navigation model (below) feeds the desktop
// sidebar, the phone bottom bar and the phone's operator sub-navigation, so a
// label is never written twice. Spec: design-system/.../pages/shell.md.
//
//   customer group «کنسول»      : My bots · New bot · Wallet · Purchases · Advertise
//   operator group «مدیریت پلتفرم»: Overview · Reports, then the groups of panel/SPEC-OPERATOR.md
//   (users and bots, finance, store and releases, infrastructure); an empty group is not shown
//   phone bottom bar            : My bots · Wallet · Purchases · Advertise (+ «مدیریت» for operators) = at most 5

type NavGroup = { label: string; icon: LucideIcon; items: Item[]; pending?: number }

type Item = { to: string; label: string; icon: LucideIcon; active: (route: string) => boolean; tab?: boolean; tabActive?: (route: string) => boolean; owner?: boolean }

function navModel(t: (k: string) => string): { console: Item[]; platform: Item[]; adminTab: Item } {
  const consoleItems: Item[] = [
    { to: '/', label: t('Workspace overview'), icon: LayoutGrid, active: (r) => r === '/', tab: true },
    { to: '/bots', label: t('My bots'), icon: BotIcon, active: (r) => r === '/bots' || r.startsWith('/bots/'), tab: true, tabActive: (r) => r === '/bots' || r.startsWith('/bots/') || r === '/new' },
    { to: '/new', label: t('New bot'), icon: Plus, active: (r) => r === '/new' },
    { to: '/packages', label: t('Packages'), icon: Boxes, active: (r) => r === '/packages' },
    { to: '/wallet', label: t('Wallet'), icon: WalletIcon, active: (r) => r === '/wallet', tab: true },
    { to: '/purchases', label: t('Purchases'), icon: Receipt, active: (r) => r === '/purchases', tab: true },
    { to: '/api-guide', label: t('Services and API'), icon: Boxes, active: (r) => r === '/api-guide' },
    { to: '/advertise', label: t('Advertise'), icon: Megaphone, active: (r) => r === '/advertise' },
    { to: '/publisher', label: t('My channels and groups'), icon: Radio, active: (r) => r === '/publisher' },
  ]
  const platform: Item[] = [
    { to: '/admin', label: t('Overview'), icon: ShieldCheck, active: (r) => r === '/admin' },
    { to: '/admin/reports', label: t('Reports'), icon: BarChart3, active: (r) => r === '/admin/reports' },
    { to: '/admin/platform-bots', label: t('Platform bots'), icon: BotIcon, active: (r) => r === '/admin/platform-bots' },
    { to: '/admin/bot-tokens', label: t('Bot tokens'), icon: KeyRound, active: (r) => r.startsWith('/admin/bot-tokens') },
    { to: '/admin/agent', label: t('Telegram agent'), icon: MessageCircle, active: (r) => r === '/admin/agent' || r.startsWith('/admin/agent/') },
    { to: '/admin/users', label: t('Users'), icon: Users, active: (r) => r === '/admin/users' || r.startsWith('/admin/users/') },
    { to: '/admin/instances', label: t('Users’ bots'), icon: BotIcon, active: (r) => r === '/admin/instances' },
    { to: '/admin/purchases', label: t('Users’ purchases'), icon: Receipt, active: (r) => r === '/admin/purchases' },
    { to: '/admin/servers', label: t('Servers'), icon: ServerCog, active: (r) => r === '/admin/servers' },
    { to: '/admin/edges', label: t('Edge servers'), icon: RadioTower, active: (r) => r === '/admin/edges' },
    { to: '/admin/monitor', label: t('Monitoring'), icon: Activity, active: (r) => r.startsWith('/admin/monitor') },
    { to: '/admin/finance', label: t('Money overview'), icon: Scale, active: (r) => r === '/admin/finance' },
    { to: '/admin/finance/ledger', label: t('Ledger'), icon: Receipt, active: (r) => r === '/admin/finance/ledger' },
    { to: '/admin/topups', label: t('Top-up requests'), icon: CreditCard, active: (r) => r === '/admin/topups' },
    { to: '/admin/finance/deposits', label: t('Deposits'), icon: ArrowDownToLine, active: (r) => r === '/admin/finance/deposits' },
    { to: '/admin/withdrawals', label: t('Withdrawals'), icon: Banknote, active: (r) => r === '/admin/withdrawals' },
    { to: '/admin/ads/settlements', label: t('Publisher settlements'), icon: HandCoins, active: (r) => r === '/admin/ads/settlements' },
    { to: '/admin/finance/reconcile', label: t('Reconciliation'), icon: FileCheck, active: (r) => r === '/admin/finance/reconcile' },
    { to: '/admin/catalog', label: t('Products and plans'), icon: Boxes, active: (r) => r === '/admin/catalog' },
    { to: '/admin/versions', label: t('Updates and versions'), icon: PackageCheck, active: (r) => r === '/admin/versions' },
    { to: '/admin/archive', label: t('Shared archive'), icon: Library, active: (r) => r === '/admin/archive' },
    { to: '/admin/ai', label: t('Artificial intelligence'), icon: Sparkles, active: (r) => r === '/admin/ai' },
    { to: '/admin/ads', label: t('Ads management'), icon: Megaphone, active: (r) => r.startsWith('/admin/ads') && r !== '/admin/ads/settlements' },
    { to: '/admin/access', label: t('Panel admins'), icon: UserCog, active: (r) => r === '/admin/access' },
    { to: '/admin/audit', label: t('Admin actions'), icon: History, active: (r) => r === '/admin/audit' },
    // owner only (me.tg_accounts): a full Telegram identity, not an ordinary operator tool
    { to: '/admin/tg-accounts', label: t('Telegram accounts'), icon: Smartphone, active: (r) => r.startsWith('/admin/tg-accounts') || r.startsWith('/admin/tg-tags'), owner: true },
  ]
  const adminTab: Item = { to: '/admin', label: t('Manage'), icon: ShieldCheck, active: (r) => r.startsWith('/admin') }
  return { console: consoleItems, platform, adminTab }
}

// The operator's open counts come from the shared cache (data.ts): the
// same 60 s cadence as before, one request for the nav, the bell and the page.
function usePending(enabled: boolean): { topups: number; withdrawals: number } {
  const route = useRoute()
  const [stats, reloadStats] = useAdminStats({ poll: 60_000, enabled })
  const [wd, reloadWd] = useAdminWithdrawals({ poll: 60_000, enabled })
  useEffect(() => {
    if (!enabled) return
    reloadStats()
    reloadWd()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [route, enabled])
  return { topups: stats.state === 'ok' ? stats.data.pending_topups : 0, withdrawals: wd.state === 'ok' ? wd.data.pending_count : 0 }
}

function Count({ n, label }: { n: number; label: string }) {
  if (n <= 0) return null
  return (
    <span className="nav-count" role="status" aria-label={label}>
      {fmtNum(n)}
    </span>
  )
}

// ── account menu ───────────────────────────────────────────────────────────

function AccountMenu({ me, placement, trigger }: { me: Me; placement: 'down' | 'up'; trigger: 'avatar' | 'row' }) {
  const { t, lang, setLang } = useT()
  const { mode, setMode } = useTheme()
  const [open, setOpen] = useState(false)
  const wrap = useRef<HTMLDivElement>(null)
  const btn = useRef<HTMLButtonElement>(null)
  const menuId = useId()

  useEffect(() => {
    if (!open) return
    const items = () => Array.from(wrap.current?.querySelectorAll<HTMLElement>('[role^="menuitem"]') ?? [])
    const checked = items().find((i) => i.getAttribute('aria-checked') === 'true')
    ;(checked ?? items()[0])?.focus()
    const down = (e: MouseEvent) => {
      if (wrap.current && !wrap.current.contains(e.target as Node)) setOpen(false)
    }
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false)
        btn.current?.focus()
      } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault()
        const list = items()
        const i = list.indexOf(document.activeElement as HTMLElement)
        list[(i + (e.key === 'ArrowDown' ? 1 : -1) + list.length) % list.length]?.focus()
      } else if (e.key === 'Tab') setOpen(false)
    }
    document.addEventListener('mousedown', down)
    document.addEventListener('keydown', key)
    return () => {
      document.removeEventListener('mousedown', down)
      document.removeEventListener('keydown', key)
    }
  }, [open])

  const themes: { id: ThemeMode; label: string }[] = [
    { id: 'light', label: t('Light') },
    { id: 'dark', label: t('Dark') },
    { id: 'system', label: t('Automatic') },
  ]
  const label = t('Account menu')
  return (
    <div className="menu-wrap" ref={wrap}>
      {trigger === 'avatar' ? (
        <button ref={btn} type="button" data-ui="acct" className="btn btn-ghost btn-icon" aria-label={label} title={label} aria-haspopup="menu" aria-expanded={open} aria-controls={menuId} onClick={() => setOpen((o) => !o)}>
          <span className="avatar-initial">
            <User size={18} aria-hidden />
          </span>
        </button>
      ) : (
        <div className="account">
          <span className="avatar-initial">
            <User size={18} aria-hidden />
          </span>
          <span className="account-id">
            <span className="account-name">{t('Account')}</span>
            <span className="account-sub">{me.telegram_id}</span>
          </span>
          <button ref={btn} type="button" data-ui="acct" className="btn btn-ghost btn-icon" aria-label={label} title={label} aria-haspopup="menu" aria-expanded={open} aria-controls={menuId} onClick={() => setOpen((o) => !o)}>
            <EllipsisVertical aria-hidden />
          </button>
        </div>
      )}
      <AnimatePresence>
      {open && (
        <m.div key="menu" id={menuId} className={'menu' + (placement === 'up' ? ' up' : '')} role="menu" aria-label={label} initial={{ opacity: 0, y: placement === 'up' ? 6 : -6, scale: 0.99 }} animate={{ opacity: 1, y: 0, scale: 1 }} exit={{ opacity: 0, y: placement === 'up' ? 4 : -4, scale: 0.99 }}>
          <div className="menu-head">
            <div className="account-name">{t('Account')}</div>
            <div className="account-sub">{me.telegram_id}</div>
          </div>
          <Separator />
          <div className="menu-label" role="presentation">
            {t('Language')}
          </div>
          {LANGS.map((l) => (
            <button key={l.code} type="button" data-ui="menu" role="menuitemradio" aria-checked={lang === l.code} lang={l.code} className="menu-item" onClick={() => setLang(l.code)}>
              {lang === l.code ? <Check aria-hidden /> : <span style={{ width: 18 }} />}
              {l.label}
            </button>
          ))}
          <Separator />
          <div className="menu-label" role="presentation">
            {t('Theme')}
          </div>
          {themes.map((th) => (
            <button key={th.id} type="button" data-ui="menu" role="menuitemradio" aria-checked={mode === th.id} className="menu-item" onClick={() => setMode(th.id)}>
              {mode === th.id ? <Check aria-hidden /> : <span style={{ width: 18 }} />}
              {th.label}
            </button>
          ))}
          <Separator />
          <button type="button" data-ui="menu" role="menuitem" className="menu-item danger" onClick={logout}>
            <LogOut aria-hidden />
            {t('Log out')}
          </button>
        </m.div>
      )}
      </AnimatePresence>
    </div>
  )
}

// ── shell ──────────────────────────────────────────────────────────────────

// useRouteAnnounce: on every route change set document.title from the h1,
// scroll to the top and (for navigation clicks, not the first load) move
// focus to the heading so keyboard and screen-reader users get the change.
function useRouteAnnounce(appName: string) {
  const route = useRoute()
  const first = useRef(true)
  useEffect(() => {
    const isFirst = first.current
    first.current = false
    if (!isFirst) window.scrollTo(0, 0)
    let stop = false
    let obs: MutationObserver | undefined
    const apply = () => {
      const h1 = document.querySelector<HTMLElement>('#main h1')
      if (!h1) return false
      document.title = (h1.textContent?.trim() || '') + ' · ' + appName
      const a = document.activeElement
      const fromNav = !a || a === document.body || !!(a as HTMLElement).closest?.('nav, .sidebar, .tabbar, .topbar')
      if (!isFirst && fromNav) h1.focus({ preventScroll: true })
      return true
    }
    document.title = appName
    const id = window.requestAnimationFrame(() => {
      if (stop || apply()) return
      const main = document.getElementById('main')
      if (!main) return
      obs = new MutationObserver(() => {
        if (apply()) obs?.disconnect()
      })
      obs.observe(main, { childList: true, subtree: true })
      window.setTimeout(() => obs?.disconnect(), 4000)
    })
    return () => {
      stop = true
      window.cancelAnimationFrame(id)
      obs?.disconnect()
    }
  }, [route, appName])
}

function useOnline(): boolean {
  const [on, setOn] = useState(() => navigator.onLine)
  useEffect(() => {
    const a = () => setOn(true)
    const b = () => setOn(false)
    window.addEventListener('online', a)
    window.addEventListener('offline', b)
    return () => {
      window.removeEventListener('online', a)
      window.removeEventListener('offline', b)
    }
  }, [])
  return on
}

export function Brand({ sub }: { sub?: string }) {
  const { t } = useT()
  return (
    <Link to="/" className="brand">
      <span className="brand-mark">
        <img src={nilLogo} alt="" width="36" height="36" />
      </span>
      <span className="brand-text">
        <span className="brand-name">{t('Nil Platform')}</span>
        {sub && <span className="brand-sub">{sub}</span>}
      </span>
    </Link>
  )
}

const RAIL_KEY = 'panel.nav.rail'

export function Shell({ me, children }: { me?: Me; children: ReactNode }) {
  const { t } = useT()
  const route = useRoute()
  const { resolved, toggle } = useTheme()
  const online = useOnline()
  const [rail, setRail] = useState(() => {
    try { return localStorage.getItem(RAIL_KEY) === '1' } catch { return false }
  })
  const [scrolled, setScrolled] = useState(false)
  const [palette, setPalette] = useState(false)
  useRouteAnnounce(t('Nil Platform'))
  const nav = navModel(t)
  const platform = nav.platform.filter((i) => (i.owner ? !!me?.tg_accounts : canOpen(me, i.to)))
  if (me?.baseprog && canOpen(me, '/admin/baseprog')) platform.push({ to: '/admin/baseprog', label: t('baseProg services'), icon: Boxes, active: (r) => r === '/admin/baseprog' })
  const { topups: pending, withdrawals: wdOpen } = usePending(can(me, 'finance_view'))
  const { alerts, ready } = useAlerts(me)
  // An admin without the overview lands on the first page they may open.
  const adminHome = platform[0]?.to
  if (adminHome) nav.adminTab.to = adminHome
  const tabs = [...nav.console.filter((i) => i.tab), ...(me?.admin && adminHome ? [nav.adminTab] : [])]
  const currentAdmin = me?.admin ? platform.find((item) => item.active(route)) : undefined
  const group = (label: string, icon: LucideIcon, items: Item[], paths: string[], pend?: number): NavGroup =>
    ({ label: t(label), icon, items: items.filter((item) => paths.includes(item.to)), pending: pend })
  const consoleGroups = [
    group('Bots', BotIcon, nav.console, ['/bots', '/new', '/packages']),
    group('Wallet and purchases', WalletIcon, nav.console, ['/wallet', '/purchases']),
  ]
  const adminGroups = [
    group('Platform bots', BotIcon, platform, ['/admin/platform-bots', '/admin/bot-tokens', '/admin/agent']),
    group('Users and bots', Users, platform, ['/admin/users', '/admin/instances', '/admin/purchases']),
    group('Financial operations', Banknote, platform, ['/admin/finance', '/admin/finance/ledger', '/admin/topups', '/admin/finance/deposits', '/admin/withdrawals', '/admin/ads/settlements', '/admin/finance/reconcile'], pending + wdOpen),
    group('Store and releases', Boxes, platform, ['/admin/catalog', '/admin/versions', '/admin/archive', '/admin/ai', '/admin/ads']),
    group('Infrastructure', ServerCog, platform, ['/admin/servers', '/admin/edges', '/admin/monitor', '/admin/tg-accounts', '/admin/baseprog']),
    group('Access and history', UserCog, platform, ['/admin/access', '/admin/audit']),
  ]
  const brandSub = me?.admin ? t('Platform operator') : t('Control panel')

  // the palette lists every page the nav model offers (admin pages only for admins)
  const palettePages: PalettePage[] = [
    ...nav.console.map((i) => ({ to: i.to, label: i.label, icon: i.icon, group: t('Console') })),
    ...(me?.admin ? platform.map((i) => ({ to: i.to, label: i.label, icon: i.icon, group: t('Platform admin') })) : []),
  ]
  useEffect(() => {
    rememberPage(route, palettePages.map((p) => p.to))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [route])

  useEffect(() => {
    const on = () => setScrolled(window.scrollY > 4)
    on()
    window.addEventListener('scroll', on, { passive: true })
    return () => window.removeEventListener('scroll', on)
  }, [])
  useEffect(() => {
    if (!me) return
    const key = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null
      const typing = !!el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName))
      if ((e.key === 'k' || e.key === 'K') && (e.ctrlKey || e.metaKey)) {
        e.preventDefault()
        setPalette(true)
      } else if (e.key === '/' && !typing && !e.ctrlKey && !e.metaKey && !e.altKey) {
        e.preventDefault()
        setPalette(true)
      }
    }
    document.addEventListener('keydown', key)
    return () => document.removeEventListener('keydown', key)
  }, [me])
  const toggleRail = () =>
    setRail((r) => {
      try { localStorage.setItem(RAIL_KEY, r ? '0' : '1') } catch { /* private mode */ }
      return !r
    })

  const drawer = useRef<HTMLDialogElement>(null)
  const drawerTitle = useId()
  useEffect(() => {
    const media = window.matchMedia('(min-width: 960px)')
    const closeOnDesktop = () => { if (media.matches) drawer.current?.close() }
    media.addEventListener('change', closeOnDesktop)
    return () => media.removeEventListener('change', closeOnDesktop)
  }, [])

  // groups: the one holding the current page is open; others toggle by hand
  const [openG, setOpenG] = useState<Record<string, boolean>>({})
  const countFor = (item: Item) => (item.to === '/admin/topups' ? pending : item.to === '/admin/withdrawals' ? wdOpen : 0)
  const navLink = (item: Item, close?: () => void, iconOnly?: boolean) => {
    const c = countFor(item)
    return (
      <Link key={item.to} to={item.to} current={item.active(route)} onClick={close} title={iconOnly ? item.label : undefined}>
        <item.icon aria-hidden />
        <span className={iconOnly ? 'sr' : 'nav-txt'}>{item.label}</span>
        {c > 0 && <Count n={c} label={t('{n} pending', { n: fmtNum(c) })} />}
      </Link>
    )
  }
  const navGroup = ({ label, icon: Icon, items, pending: count = 0 }: NavGroup, close?: () => void, asRail?: boolean) => {
    if (items.length === 0) return null
    // One page needs no group around it.
    if (items.length === 1) return navLink(items[0]!, close, asRail)
    const active = items.some((item) => item.active(route))
    if (asRail) {
      return (
        <Link key={label} to={items[0]!.to} current={active} title={label} onClick={close}>
          <Icon aria-hidden />
          <span className="sr">{label}</span>
          {count > 0 && <Count n={count} label={t('{n} pending', { n: fmtNum(count) })} />}
        </Link>
      )
    }
    const open = openG[label] ?? active
    return (
      <div key={label}>
        <button type="button" className="nav-gbtn" aria-expanded={open} data-active={active || undefined} onClick={() => setOpenG((g) => ({ ...g, [label]: !open }))}>
          <Icon aria-hidden />
          <span>{label}</span>
          {count > 0 && <Count n={count} label={t('{n} pending', { n: fmtNum(count) })} />}
          <ChevronDown className="nav-chevron" aria-hidden />
        </button>
        <AnimatePresence initial={false}>
          {open && (
            <m.div key="children" className="nav-children" initial={{ opacity: 0, y: -4 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0, y: -4 }}>
              {items.map((item) => navLink(item, close))}
            </m.div>
          )}
        </AnimatePresence>
      </div>
    )
  }
  const navigation = (close?: () => void, asRail?: boolean) => (
    <nav className="nav" aria-label={t('Main navigation')}>
      <div className="nav-group">
        <div className="nav-label"><span>{t('Console')}</span></div>
        {nav.console.filter((item) => item.to === '/').map((item) => navLink(item, close, asRail))}
        {consoleGroups.map((entry) => navGroup(entry, close, asRail))}
        {nav.console.filter((item) => item.to === '/advertise' || item.to === '/api-guide' || (item.to === '/publisher' && me?.ads !== false)).map((item) => navLink(item, close, asRail))}
      </div>
      {me?.admin && (
        <div className="nav-group nav-op">
          <div className="nav-label"><span>{t('Platform admin')}</span></div>
          {platform.filter((item) => item.to === '/admin' || item.to === '/admin/reports').map((item) => navLink(item, close, asRail))}
          {adminGroups.map((entry) => navGroup(entry, close, asRail))}
        </div>
      )}
    </nav>
  )
  const collapse = rail ? t('Expand the menu') : t('Collapse the menu')

  return (
    <div className="shell" data-rail={rail ? '1' : undefined}>
      <a className="skip-link" href="#main" onClick={(e) => {
        e.preventDefault()
        document.getElementById('main')?.focus()
      }}>
        {t('Skip to content')}
      </a>

      <aside className="sidebar">
        <div className="sb-head">
          <Brand sub={brandSub} />
          {me && (
            <button type="button" className="sb-toggle" aria-label={collapse} title={collapse} aria-pressed={rail} onClick={toggleRail}>
              <PanelLeftClose aria-hidden />
            </button>
          )}
        </div>
        {navigation(undefined, rail)}
        {me && (
          <div className="sidebar-foot">
            <AccountMenu me={me} placement="up" trigger="row" />
          </div>
        )}
      </aside>

      <div className="main-col">
        <header className="topbar" data-scrolled={scrolled ? '1' : undefined}>
          {me && <button className="btn btn-ghost btn-icon cb-menu-btn" type="button" aria-label={t('Main navigation')} aria-haspopup="dialog" onClick={() => drawer.current?.showModal()}>
            <Menu aria-hidden />
          </button>}
          <Brand />
          {me && (
            <button type="button" className="gsearch" aria-label={t('Search pages, bots and actions')} aria-haspopup="dialog" onClick={() => setPalette(true)}>
              <Search aria-hidden />
              <span>{t('Search pages, bots and actions')}</span>
              <span className="kbd" aria-hidden>Ctrl K</span>
            </button>
          )}
          <span className="spacer" />
          {me && <button type="button" className="btn btn-ghost btn-icon cb-search-icon" aria-label={t('Search pages, bots and actions')} aria-haspopup="dialog" onClick={() => setPalette(true)}><Search aria-hidden /></button>}
          {me && <AlertBell alerts={alerts} ready={ready} />}
          <button type="button" className="btn btn-ghost btn-icon cb-theme" title={t('Theme')} aria-label={t('Theme')} aria-pressed={resolved === 'dark'} onClick={toggle}>
            {resolved === 'dark' ? <Sun aria-hidden /> : <Moon aria-hidden />}
          </button>
          {me && <AccountMenu me={me} placement="down" trigger="avatar" />}
        </header>
        {currentAdmin && (
          <div className="admin-subnav">
            <button type="button" className="btn btn-ghost nav-mobile-section" aria-haspopup="dialog"
              aria-label={t('Platform admin navigation')} onClick={() => drawer.current?.showModal()}>
              <currentAdmin.icon size={17} aria-hidden />
              {currentAdmin.label}
              <ChevronDown size={15} aria-hidden />
            </button>
          </div>
        )}
        {!online && (
          <div className="content-banner" role="status">
            <WifiOff aria-hidden /> {t('You are offline')}
          </div>
        )}
        <main className="content" id="main" tabIndex={-1}>
          <PageMotion route={route}>{children}</PageMotion>
        </main>
      </div>

      {me && (
        <dialog ref={drawer} className="cb-drawer" aria-labelledby={drawerTitle} onClick={(event) => {
          if (event.target === event.currentTarget) drawer.current?.close()
        }}>
          <div className="cb-drawer-inner">
            <div className="sb-head">
              <Brand sub={brandSub} />
              <span className="sr" id={drawerTitle}>{t('Main navigation')}</span>
              <button type="button" className="btn btn-ghost btn-icon" aria-label={t('Close')} onClick={() => drawer.current?.close()}>
                <X aria-hidden />
              </button>
            </div>
            {navigation(() => drawer.current?.close())}
            <div className="sidebar-foot">
              <AccountMenu me={me} placement="up" trigger="row" />
            </div>
          </div>
        </dialog>
      )}

      {me && <CommandPalette open={palette} onClose={() => setPalette(false)} me={me} pages={palettePages} />}

      {me && (
        <nav className="tabbar" aria-label={t('Main navigation')}>
          {tabs.map((i) => (
            <Link key={i.to} to={i.to} current={(i.tabActive ?? i.active)(route)}>
              <span className="tab-ico">{(i.tabActive ?? i.active)(route) && <m.span layoutId="console-tabbar-active" className="tab-pill" aria-hidden />}<i.icon aria-hidden />
              {i === nav.adminTab && pending + wdOpen > 0 && <Count n={pending + wdOpen} label={t('{n} pending', { n: fmtNum(pending + wdOpen) })} />}</span>
              <span>{i.label}</span>
            </Link>
          ))}
        </nav>
      )}
    </div>
  )
}
