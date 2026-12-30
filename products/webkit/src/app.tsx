// The product panel's frame: providers, the signed-in admin (loaded once and
// shared through useMe), the shell with this product's navigation, and the
// page for the current hash route. A product only supplies the parts that
// differ (see AppConfig).

import { createContext, useContext, useEffect, type ComponentType, type ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import { I18nProvider, useT } from './i18n'
import { useLoad, useRoute } from './lib'
import type { Routes } from './routes'
import { AppShell, type PaletteAction, type PaletteRecord, type ShellAlert } from './shell'
import { ErrorBoundary, Notice, Skeleton, ThemeProvider, ToastProvider } from './ui'

/** What the kit needs to know about the signed-in admin. */
export type BaseMe<P extends string> = {
  telegram_id: number
  owner: boolean
  instance: string
  bot_username: string
  perms: Partial<Record<P, boolean>>
}

type T = (key: string, params?: Record<string, string | number>) => string

export type AppConfig<M extends BaseMe<P>, P extends string, G extends string = never> = {
  /** Product name as a dictionary key; shown in the brand and the document title. */
  name: string
  brandIcon: LucideIcon
  /** Prefix for the localStorage keys of this product (rail, recent pages). */
  storageKey: string
  loadMe: () => Promise<M>
  routes: Routes<P, G>
  /** Shown for an unknown path and for a page the admin lacks the permission for. */
  Dashboard: ComponentType
  /** Navigation groups (empty: a flat sidebar). */
  groups: { id: G; label: string; icon: LucideIcon }[]
  /** A hook: rows for the alert centre and optional counts per nav path. */
  useAlerts: (me: M | undefined) => { alerts: ShellAlert[]; badges: Record<string, number> }
  /** Records the command palette can search (called once, on first open). */
  loadRecords: (t: T) => Promise<PaletteRecord[]>
  /** Palette actions the admin can run. */
  actions: (me: M | undefined, t: T) => PaletteAction[]
  /** Document-title labels for hash paths that have no route of their own. */
  titles?: Record<string, string>
}

/** Builds the product's App component and its useMe hook. */
export function createApp<M extends BaseMe<P>, P extends string, G extends string = never>(cfg: AppConfig<M, P, G>): { App: () => ReactNode; useMe: () => M } {
  const MeContext = createContext<M | null>(null)

  function useMe(): M {
    const me = useContext(MeContext)
    if (!me) throw new Error('useMe outside App')
    return me
  }

  function Root() {
    const { t } = useT()
    const [me, reload] = useLoad(cfg.loadMe, [])
    if (me.state === 'loading')
      return (
        <Shell>
          <Skeleton rows={5} />
        </Shell>
      )
    if (me.state === 'error')
      return (
        <Shell>
          <Notice kind="error">
            {t(me.error)}{' '}
            <button type="button" className="ghost" onClick={reload}>
              {t('Try again')}
            </button>
          </Notice>
        </Shell>
      )
    return (
      <MeContext.Provider value={me.data}>
        <Shell me={me.data}>
          <Routes />
        </Shell>
      </MeContext.Provider>
    )
  }

  // A route the admin lacks the permission for, and a path nobody registered,
  // both show the dashboard.
  function Routes() {
    const route = useRoute()
    const me = useMe()
    const { t } = useT()
    const { findRoute, allowed, navRoutes, navActive } = cfg.routes
    const found = findRoute(route)
    const page = found && allowed(found.route, me.perms) ? found.route : undefined
    const label = page?.nav?.label ?? navRoutes.find((item) => navActive(item, route))?.nav.label ?? cfg.titles?.[route] ?? 'Dashboard'
    useEffect(() => {
      document.title = t(label) + ' · ' + t(cfg.name)
    }, [label, t])
    // keyed by the route so leaving a failed page clears the failure.
    return <ErrorBoundary key={route}>{!found || !page ? <cfg.Dashboard /> : found.route.element(found.params)}</ErrorBoundary>
  }

  function Shell({ me, children }: { me?: M; children: ReactNode }) {
    const { t } = useT()
    const route = useRoute()
    const { alerts, badges } = cfg.useAlerts(me)
    const { navRoutes, allowed, navActive } = cfg.routes
    const items = navRoutes
      .filter((r) => allowed(r, me?.perms))
      .map((r) => ({ path: r.path, label: r.nav.label, icon: r.nav.icon, phone: r.nav.phone, group: r.nav.group, active: navActive(r, route), badge: badges[r.path] }))
    const botName = me?.bot_username ? '@' + me.bot_username : me?.instance
    return (
      <AppShell
        brand={{ name: t(cfg.name), icon: cfg.brandIcon, sub: botName }}
        storageKey={cfg.storageKey}
        items={items}
        groups={cfg.groups}
        account={me ? { id: me.telegram_id, owner: me.owner } : undefined}
        alerts={alerts}
        loadRecords={me ? () => cfg.loadRecords(t) : undefined}
        actions={cfg.actions(me, t)}
      >
        {children}
      </AppShell>
    )
  }

  function App() {
    return (
      <I18nProvider>
        <ThemeProvider>
          <ToastProvider>
            <Root />
          </ToastProvider>
        </ThemeProvider>
      </I18nProvider>
    )
  }

  return { App, useMe }
}
