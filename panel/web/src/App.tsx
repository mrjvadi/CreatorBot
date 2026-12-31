import { ApiGuidePage } from './pages/ApiGuide'
import { AdminCatalogPage } from './pages/admin/Catalog'
import { TrafficPage } from './pages/Traffic'
import { AdminTrafficPage } from './pages/admin/Traffic'
import { Component, createContext, useContext, useEffect } from 'react'
import { api, ApiError, type Me } from './api'
import { I18nProvider, useT } from './i18n'
import { logout, useLoad, useRoute } from './lib'
import { Shell } from './Shell'
import { MotionProvider } from '@kit/components/motion'
import { ErrorState, LinkButton, PageHeader, Skeleton, ThemeProvider, ToastProvider } from './ui'
import { KitPage } from './pages/Kit'
import { LoginPage } from './pages/Login'
import { EnterPage } from './pages/Enter'
import { DashboardPage } from './pages/Dashboard'
import { BotsPage } from './pages/Bots'
import { BotPage } from './pages/Bot'
import { NewBotPage } from './pages/NewBot'
import { PackagesPage } from './pages/packages'
import { WalletPage } from './pages/Wallet'
import { PurchasesPage } from './pages/Purchases'
import { AdvertisePage } from './pages/Advertise'
import { AdminAdReportPage, AdminAdReportsPage, AdReportPage, AdReportsPage } from './pages/AdReports'
import { PublisherPage } from './pages/Publisher'
import { BaseProgPage } from './pages/admin/BaseProg'
import { AdminReportsPage } from './pages/admin/Reports'
import { PlatformBotsPage } from './pages/admin/PlatformBots'
import { MemberBotsPage } from './pages/admin/MemberBots'
import { BotTokensPage } from './pages/admin/botTokens/Page'
import { AgentPage } from './pages/admin/agent/AgentPage'
import { agentRoute } from './pages/admin/agent/route'
import { AdminUserPage, AdminUsers } from './pages/admin/AdminUsers'
import { AccessPage } from './pages/admin/access/Admins'
import { MonitorStatusPage } from './pages/admin/monitor/Status'
import { MonitorBotPage } from './pages/admin/monitor/Bot'
import { MonitorErrorsPage } from './pages/admin/monitor/Errors'
import { MonitorAlertsPage } from './pages/admin/monitor/Alerts'
import { MonitorHistoryPage } from './pages/admin/monitor/History'
import { MonitorSettingsPage } from './pages/admin/monitor/Settings'
import { AuditPage } from './pages/admin/access/Audit'
import { canOpen } from './access'
import { AdminOverviewPage, AdminInstancesPage, AdminPurchasesPage, AdminServersPage, AdminEdgesPage, AdminTopupsPage, AdminWithdrawalsPage, AdminVersionsPage, AdminArchivePage, AdminTgAccountsPage, AdminTgAccountPage, AdminTgTagsPage, AdminTgTagPage, AdsOverviewPage, AdsCampaignsPage, AdsCategoriesPage, AdsPricingPage, AdsSettlementsPage, AdsPublishersPage, AdsVerifyPage, AdsAuditPage, AdminAIPage, FinanceOverviewPage, FinanceLedgerPage, FinanceDepositsPage, FinanceReconcilePage } from './pages/admin'

// The hub serves this app on / (the console) and /login. Inside the console
// pages are hash routes, so the server has one page to serve and the
// product panels under /bots/<id>/ are ordinary links.

const MeContext = createContext<Me | null>(null)

export function useMe(): Me {
  const me = useContext(MeContext)
  if (!me) throw new Error('useMe outside App')
  return me
}

export function App() {
  return (
    <MotionProvider>
      <I18nProvider>
        <ThemeProvider>
          <ToastProvider>{window.location.pathname === '/login' ? <LoginPage /> : window.location.pathname.startsWith('/enter/') ? <EnterPage /> : <Root />}</ToastProvider>
        </ThemeProvider>
      </I18nProvider>
    </MotionProvider>
  )
}

// Keep navigation usable if a single page cannot render. Retry remounts
// only the current page and never replays an action from a form.
class PageBoundary extends Component<{ route: string }, { failed: boolean }> {
  state = { failed: false }

  static getDerivedStateFromError() {
    return { failed: true }
  }

  render() {
    if (this.state.failed) return <ErrorState onRetry={() => this.setState({ failed: false })} />
    return <Routes route={this.props.route} />
  }
}

function Root() {
  const route = useRoute()
  const [me] = useLoad(() => api.me(), [])
  useEffect(() => {
    if (me.state === 'error' && me.error === 'login required') {
      window.location.replace('/login?next=' + encodeURIComponent(window.location.pathname + window.location.search + window.location.hash))
    }
  }, [me])
  if (me.state === 'loading')
    return (
      <Shell>
        <Skeleton.Page />
      </Shell>
    )
  if (me.state === 'error')
    return (
      <Shell>
        <ErrorState error={me.error} onRetry={() => window.location.reload()} />
      </Shell>
    )
  return (
    <MeContext.Provider value={me.data}>
      <Shell me={me.data}>
        <PageBoundary key={route} route={route} />
      </Shell>
    </MeContext.Provider>
  )
}

function Routes({ route }: { route: string }) {
  const me = useMe()
  const m = route.match(/^\/bots\/([^/]+)$/)
  if (m && m[1]) return <BotPage id={decodeURIComponent(m[1])} />
  if (route.startsWith('/admin') && !canOpen(me, route)) return <Forbidden />
  const botReports = route.match(/^\/bots\/([^/]+)\/reports$/)?.[1]
  if (botReports) return <AdReportsPage instance={decodeURIComponent(botReports)} />
  const report = route.match(/^(\/admin\/ads)?\/reports\/([0-9A-Za-z]+)$/)
  if (report?.[2]) return report[1] ? <AdminAdReportPage id={report[2]} /> : <AdReportPage id={report[2]} />
  // the owner's page: a full Telegram identity, so a plain operator is refused too
  if (route.startsWith('/admin/tg-accounts')) {
    if (!me.tg_accounts) return <Forbidden owner />
    const a = route.match(/^\/admin\/tg-accounts\/([^/]+)$/)
    return a && a[1] ? <AdminTgAccountPage name={decodeURIComponent(a[1])} /> : <AdminTgAccountsPage />
  }
  if (route.startsWith('/admin/tg-tags')) {
    if (!me.tg_accounts) return <Forbidden owner />
    const g = route.match(/^\/admin\/tg-tags\/([^/]+)$/)
    return g && g[1] ? <AdminTgTagPage key={g[1]} id={decodeURIComponent(g[1])} /> : <AdminTgTagsPage />
  }
  if (route === '/__kit' && (import.meta.env.DEV || new URLSearchParams(window.location.search).get('kit') === '1')) return <KitPage />
  // one element for every tab, so the unsaved draft survives moving between them
  const agent = agentRoute(route)
  if (agent !== null) return <AgentPage {...agent} />
  const userID = route.match(/^\/admin\/users\/([0-9]+)$/)?.[1]
  if (userID) return <AdminUserPage key={userID} id={userID} />
  const tokenBot = route.match(/^\/admin\/bot-tokens(?:\/([a-z]+))?$/)
  if (tokenBot) return <BotTokensPage bot={tokenBot[1]} />
  const monitored = route.match(/^\/admin\/monitor\/bots\/([^/]+)$/)?.[1]
  if (monitored) return <MonitorBotPage key={monitored} id={decodeURIComponent(monitored)} />
  switch (route) {
    case '/admin/monitor':
      return <MonitorStatusPage />
    case '/admin/monitor/errors':
      return <MonitorErrorsPage />
    case '/admin/monitor/alerts':
      return <MonitorAlertsPage />
    case '/admin/monitor/history':
      return <MonitorHistoryPage />
    case '/admin/monitor/settings':
      return <MonitorSettingsPage />
    case '/bots':
      return <BotsPage />
    case '/new':
      return <NewBotPage />
    case '/packages':
      return <PackagesPage />
    case '/traffic':
      return <TrafficPage />
    case '/wallet':
      return <WalletPage />
    case '/purchases':
      return <PurchasesPage />
    case '/api-guide':
      return <ApiGuidePage />
    case '/reports':
      return <AdReportsPage />
    case '/admin/ads/reports':
      return <AdminAdReportsPage />
    case '/advertise':
      return <AdvertisePage />
    case '/publisher':
      return <PublisherPage />
    case '/admin':
      return <AdminOverviewPage />
    case '/admin/access':
      return <AccessPage />
    case '/admin/audit':
      return <AuditPage />
    case '/admin/member-bots':
      return <MemberBotsPage />
    case '/admin/platform-bots':
      return <PlatformBotsPage />
    case '/admin/reports':
      return <AdminReportsPage />
    case '/admin/baseprog':
      return me.baseprog ? <BaseProgPage /> : <Forbidden />
    case '/admin/users':
      return <AdminUsers />
    case '/admin/instances':
      return <AdminInstancesPage />
    case '/admin/purchases':
      return <AdminPurchasesPage />
    case '/admin/servers':
      return <AdminServersPage />
    case '/admin/edges':
      return <AdminEdgesPage />
    case '/admin/topups':
      return <AdminTopupsPage />
    case '/admin/finance':
      return <FinanceOverviewPage />
    case '/admin/finance/ledger':
      return <FinanceLedgerPage />
    case '/admin/finance/deposits':
      return <FinanceDepositsPage />
    case '/admin/finance/reconcile':
      return <FinanceReconcilePage />
    case '/admin/withdrawals':
      return <AdminWithdrawalsPage />
    case '/admin/traffic':
      return <AdminTrafficPage />
    case '/admin/catalog':
      return <AdminCatalogPage />
    case '/admin/versions':
      return <AdminVersionsPage />
    case '/admin/archive':
      return <AdminArchivePage />
    case '/admin/ai':
      return <AdminAIPage />
    case '/admin/ads':
      return <AdsOverviewPage />
    case '/admin/ads/campaigns':
      return <AdsCampaignsPage />
    case '/admin/ads/categories':
      return <AdsCategoriesPage />
    case '/admin/ads/publishers':
      return <AdsPublishersPage />
    case '/admin/ads/verify':
      return <AdsVerifyPage />
    case '/admin/ads/audit':
      return <AdsAuditPage />
    case '/admin/ads/pricing':
      return <AdsPricingPage />
    case '/admin/ads/settlements':
      return <AdsSettlementsPage />
    default:
      return <DashboardPage />
  }
}

function Forbidden({ owner }: { owner?: boolean }) {
  const { t } = useT()
  return (
    <>
      <PageHeader title={t('This page is not for you')} lead={owner ? t('It is only open to the owners of the platform’s Telegram accounts.') : t('It is only open to platform admins.')} />
      <div>
        <LinkButton to="/" variant="secondary">
          {t('Back to my bots')}
        </LinkButton>
      </div>
    </>
  )
}

export { logout }

export { ApiError }
