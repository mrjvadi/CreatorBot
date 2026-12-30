import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { Banknote, Boxes, Bot as BotIcon, Check, CreditCard, EllipsisVertical, LayoutGrid, LogOut, Menu, Moon, Sun, Megaphone, PackageCheck, Plus, Receipt, Search, ServerCog, ShieldCheck, Smartphone, User, Users, Wallet as WalletIcon, WifiOff, X, type LucideIcon } from 'lucide-react'
import type { Me } from './api'
import { LANGS, useT } from './i18n'
import { adminWithdrawals, api } from './api'
import { Link, logout, n as fmtNum, useRoute } from './lib'
import { NavTabs, useTheme, type ThemeMode } from './ui'

// The frame of the console. ONE navigation model (below) feeds the desktop
// sidebar, the phone bottom bar and the phone's operator sub-navigation, so a
// label is never written twice. Spec: design-system/.../pages/shell.md.
//
//   customer group «کنسول»      : My bots · New bot · Wallet · Purchases · Advertise
//   operator group «مدیریت پلتفرم»: Overview · Users' bots · Users' purchases · Servers · Top-up requests · Ads management
//   phone bottom bar            : My bots · Wallet · Purchases · Advertise (+ «مدیریت» for operators) = at most 5

type Item = { to: string; label: string; icon: LucideIcon; active: (route: string) => boolean; tab?: boolean; tabActive?: (route: string) => boolean; owner?: boolean }

function navModel(t: (k: string) => string): { console: Item[]; platform: Item[]; adminTab: Item } {
  const consoleItems: Item[] = [
    { to: '/', label: t('Workspace overview'), icon: LayoutGrid, active: (r) => r === '/', tab: true },
    { to: '/bots', label: t('My bots'), icon: BotIcon, active: (r) => r === '/bots' || r.startsWith('/bots/'), tab: true, tabActive: (r) => r === '/bots' || r.startsWith('/bots/') || r === '/new' },
    { to: '/new', label: t('New bot'), icon: Plus, active: (r) => r === '/new' },
    { to: '/wallet', label: t('Wallet'), icon: WalletIcon, active: (r) => r === '/wallet', tab: true },
    { to: '/purchases', label: t('Purchases'), icon: Receipt, active: (r) => r === '/purchases', tab: true },
    { to: '/advertise', label: t('Advertise'), icon: Megaphone, active: (r) => r === '/advertise' },
  ]
  const platform: Item[] = [
    { to: '/admin', label: t('Overview'), icon: ShieldCheck, active: (r) => r === '/admin' },
    { to: '/admin/users', label: t('Users'), icon: Users, active: (r) => r === '/admin/users' || r.startsWith('/admin/users/') },
    { to: '/admin/instances', label: t('Users’ bots'), icon: BotIcon, active: (r) => r === '/admin/instances' },
    { to: '/admin/purchases', label: t('Users’ purchases'), icon: Receipt, active: (r) => r === '/admin/purchases' },
    { to: '/admin/servers', label: t('Servers'), icon: ServerCog, active: (r) => r === '/admin/servers' },
    { to: '/admin/topups', label: t('Top-up requests'), icon: CreditCard, active: (r) => r === '/admin/topups' },
    { to: '/admin/withdrawals', label: t('Withdrawals'), icon: Banknote, active: (r) => r === '/admin/withdrawals' },
    { to: '/admin/versions', label: t('Updates and versions'), icon: PackageCheck, active: (r) => r === '/admin/versions' },
    { to: '/admin/ads', label: t('Ads management'), icon: Megaphone, active: (r) => r.startsWith('/admin/ads') },
    // owner only (me.tg_accounts): a full Telegram identity, not an ordinary operator tool
    { to: '/admin/tg-accounts', label: t('Telegram accounts'), icon: Smartphone, active: (r) => r.startsWith('/admin/tg-accounts'), owner: true },
  ]
  const adminTab: Item = { to: '/admin', label: t('Manage'), icon: ShieldCheck, active: (r) => r.startsWith('/admin') }
  return { console: consoleItems, platform, adminTab }
}

// lane B: the operator's pending top-up count, refreshed every minute, shown
// on the «Top-up requests» entry and the phone «Manage» tab.
function usePendingTopups(enabled: boolean): number {
  const [c, setC] = useState(0)
  useEffect(() => {
    if (!enabled) return
    let live = true
    const load = () => api.admin.stats().then((s) => live && setC(s.pending_topups), () => {})
    load()
    const id = window.setInterval(load, 60_000)
    const on = () => load()
    window.addEventListener('hashchange', on)
    return () => {
      live = false
      window.clearInterval(id)
      window.removeEventListener('hashchange', on)
    }
  }, [enabled])
  return c
}

// The operator's open withdrawals (pending + processing), same cadence. A
// wallet that does not answer simply shows no count.
function usePendingWithdrawals(enabled: boolean): number {
  const [c, setC] = useState(0)
  useEffect(() => {
    if (!enabled) return
    let live = true
    const load = () => adminWithdrawals.totals().then((s) => live && setC(s.pending_count), () => live && setC(0))
    load()
    const id = window.setInterval(load, 60_000)
    const on = () => load()
    window.addEventListener('hashchange', on)
    return () => {
      live = false
      window.clearInterval(id)
      window.removeEventListener('hashchange', on)
    }
  }, [enabled])
  return c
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
      {open && (
        <div id={menuId} className={'menu' + (placement === 'up' ? ' up' : '')} role="menu" aria-label={label}>
          <div className="menu-head">
            <div className="account-name">{t('Account')}</div>
            <div className="account-sub">{me.telegram_id}</div>
          </div>
          <hr />
          <div className="menu-label" role="presentation">
            {t('Language')}
          </div>
          {LANGS.map((l) => (
            <button key={l.code} type="button" data-ui="menu" role="menuitemradio" aria-checked={lang === l.code} lang={l.code} className="menu-item" onClick={() => setLang(l.code)}>
              {lang === l.code ? <Check aria-hidden /> : <span style={{ width: 18 }} />}
              {l.label}
            </button>
          ))}
          <hr />
          <div className="menu-label" role="presentation">
            {t('Theme')}
          </div>
          {themes.map((th) => (
            <button key={th.id} type="button" data-ui="menu" role="menuitemradio" aria-checked={mode === th.id} className="menu-item" onClick={() => setMode(th.id)}>
              {mode === th.id ? <Check aria-hidden /> : <span style={{ width: 18 }} />}
              {th.label}
            </button>
          ))}
          <hr />
          <button type="button" data-ui="menu" role="menuitem" className="menu-item danger" onClick={logout}>
            <LogOut aria-hidden />
            {t('Log out')}
          </button>
        </div>
      )}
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

export function Brand() {
  const { t } = useT()
  return (
    <Link to="/" className="brand">
      <span className="brand-mark">
        <LayoutGrid size={18} aria-hidden />
      </span>
      <span>{t('Bot platform')}</span>
    </Link>
  )
}

export function Shell({ me, children }: { me?: Me; children: ReactNode }) {
  const { t } = useT()
  const route = useRoute()
  const { resolved, toggle } = useTheme()
  const [search, setSearch] = useState('')
  const online = useOnline()
  useRouteAnnounce(t('Bot platform'))
  const nav = navModel(t)
  const platform = nav.platform.filter((i) => !i.owner || !!me?.tg_accounts)
  if (me?.baseprog) platform.push({ to: '/admin/baseprog', label: t('baseProg services'), icon: Boxes, active: (r) => r === '/admin/baseprog' })
  const pending = usePendingTopups(!!me?.admin)
  const wdOpen = usePendingWithdrawals(!!me?.admin)
  const pendingLabel = t('{n} pending', { n: fmtNum(pending) })
  const tabs = [...nav.console.filter((i) => i.tab), ...(me?.admin ? [nav.adminTab] : [])]
  const inAdmin = !!me?.admin && route.startsWith('/admin')

  const drawer = useRef<HTMLDialogElement>(null)
  const drawerTitle = useId()
  useEffect(() => {
    const media = window.matchMedia('(min-width: 960px)')
    const closeOnDesktop = () => { if (media.matches) drawer.current?.close() }
    media.addEventListener('change', closeOnDesktop)
    return () => media.removeEventListener('change', closeOnDesktop)
  }, [])
  const navigation = (close?: () => void) => (
    <nav className="nav" aria-label={t('Main navigation')}>
      <div className="nav-group">
        <div className="nav-label">{t('Console')}</div>
        {nav.console.map((i) => (
          <Link key={i.to} to={i.to} current={i.active(route)} onClick={close}>
            <i.icon aria-hidden /> {i.label}
          </Link>
        ))}
      </div>
      {me?.admin && (
        <div className="nav-group nav-op">
          <div className="nav-label">{t('Platform admin')}</div>
          <p className="nav-caption">{t('Only for platform admins')}</p>
          {platform.map((i) => (
            <Link key={i.to} to={i.to} current={i.active(route)} onClick={close}>
              <i.icon aria-hidden /> {i.label}
              {i.to === '/admin/topups' && <Count n={pending} label={pendingLabel} />}
              {i.to === '/admin/withdrawals' && <Count n={wdOpen} label={t('{n} pending', { n: fmtNum(wdOpen) })} />}
            </Link>
          ))}
        </div>
      )}
    </nav>
  )

  return (
    <div className="shell telecloud-shell">
      <a className="skip-link" href="#main" onClick={(e) => {
        e.preventDefault()
        document.getElementById('main')?.focus()
      }}>
        {t('Skip to content')}
      </a>

      <aside className="sidebar">
        <Brand />
        {navigation()}
        {me && (
          <div className="sidebar-foot">
            <AccountMenu me={me} placement="up" trigger="row" />
          </div>
        )}
      </aside>

      <div className="main-col">
        <header className="topbar">
          {me && <button className="btn btn-ghost btn-icon cloud-mobile-menu" type="button" aria-label={t('Main navigation')} aria-haspopup="dialog" onClick={() => drawer.current?.showModal()}>
            <Menu size={20} aria-hidden />
          </button>}
          <Brand />
          {me && <form className="cloud-top-search" role="search" onSubmit={(event) => {
            event.preventDefault()
            const query = search.trim()
            window.location.hash = '/bots' + (query ? '?' + new URLSearchParams({ q: query }) : '')
          }}>
            <button type="submit" className="btn btn-ghost btn-icon" aria-label={t('Search bots')}><Search size={18} aria-hidden /></button>
            <input type="search" value={search} onChange={(event) => setSearch(event.target.value)} placeholder={t('Search bots')} aria-label={t('Search bots')} />
          </form>}
          <span className="spacer" />
          {me && <Link to="/new" className="btn btn-primary cloud-top-create"><Plus size={18} aria-hidden />{t('New bot')}</Link>}
          <button type="button" className="btn btn-ghost btn-icon" title={t('Theme')} aria-label={t('Theme')} aria-pressed={resolved === 'dark'} onClick={toggle}>
            {resolved === 'dark' ? <Sun size={18} aria-hidden /> : <Moon size={18} aria-hidden />}
          </button>
          {me && <AccountMenu me={me} placement="down" trigger="avatar" />}
        </header>
        {inAdmin && (
          <div className="admin-subnav">
            <NavTabs label={t('Platform admin navigation')} items={platform.map((i) => ({ to: i.to, label: i.to === '/admin/topups' ? <>{i.label}<Count n={pending} label={pendingLabel} /></> : i.to === '/admin/withdrawals' ? <>{i.label}<Count n={wdOpen} label={t('{n} pending', { n: fmtNum(wdOpen) })} /></> : i.label, active: i.active(route) }))} />
          </div>
        )}
        {!online && (
          <div className="content-banner" role="status">
            <WifiOff aria-hidden /> {t('You are offline')}
          </div>
        )}
        <main className="content" id="main" tabIndex={-1}>
          {children}
        </main>
      </div>

      {me && (
        <dialog ref={drawer} className="cloud-drawer" aria-labelledby={drawerTitle} onClick={(event) => {
          if (event.target === event.currentTarget) drawer.current?.close()
        }}>
          <div className="cloud-drawer-inner">
            <div className="cloud-drawer-head">
              <strong id={drawerTitle}>{t('Main navigation')}</strong>
              <button type="button" className="btn btn-ghost btn-icon" aria-label={t('Close')} onClick={() => drawer.current?.close()}>
                <X size={20} aria-hidden />
              </button>
            </div>
            {navigation(() => drawer.current?.close())}
          </div>
        </dialog>
      )}

      {me && (
        <nav className="tabbar" aria-label={t('Main navigation')}>
          {tabs.map((i) => (
            <Link key={i.to} to={i.to} current={(i.tabActive ?? i.active)(route)}>
              <i.icon aria-hidden /> {i.label}
              {i === nav.adminTab && <Count n={pending + wdOpen} label={t('{n} pending', { n: fmtNum(pending + wdOpen) })} />}
            </Link>
          ))}
        </nav>
      )}
    </div>
  )
}
