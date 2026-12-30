import { createContext, useContext, useEffect } from 'react'
import { api, ApiError, type Me } from './api'
import { I18nProvider, useT } from './i18n'
import { logout, useLoad, useRoute } from './lib'
import { Shell } from './Shell'
import { ErrorState, LinkButton, PageHeader, Skeleton, ThemeProvider, ToastProvider } from './ui'
import { KitPage } from './pages/Kit'
import { LoginPage } from './pages/Login'
import { DashboardPage } from './pages/Dashboard'
import { BotsPage } from './pages/Bots'
import { BotPage } from './pages/Bot'
import { NewBotPage } from './pages/NewBot'
import { WalletPage } from './pages/Wallet'
import { PurchasesPage } from './pages/Purchases'
import { AdvertisePage } from './pages/Advertise'
import { BaseProgPage } from './pages/admin/BaseProg'
import { AdminUserPage, AdminUsers } from './pages/admin/AdminUsers'
import { AdminOverviewPage, AdminInstancesPage, AdminPurchasesPage, AdminServersPage, AdminTopupsPage, AdminWithdrawalsPage, AdminVersionsPage, AdminTgAccountsPage, AdminTgAccountPage, AdsOverviewPage, AdsCampaignsPage, AdsCategoriesPage, AdsPricingPage, AdsSettlementsPage } from './pages/admin'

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
    <I18nProvider>
      <ThemeProvider>
        <ToastProvider>{window.location.pathname === '/login' ? <LoginPage /> : <Root />}</ToastProvider>
      </ThemeProvider>
    </I18nProvider>
  )
}

function Root() {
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
        <Routes />
      </Shell>
    </MeContext.Provider>
  )
}

function Routes() {
  const route = useRoute()
  const me = useMe()
  const m = route.match(/^\/bots\/([^/]+)$/)
  if (m && m[1]) return <BotPage id={decodeURIComponent(m[1])} />
  if (route.startsWith('/admin') && !me.admin) return <Forbidden />
  // the owner's page: a full Telegram identity, so a plain operator is refused too
  if (route.startsWith('/admin/tg-accounts')) {
    if (!me.tg_accounts) return <Forbidden owner />
    const a = route.match(/^\/admin\/tg-accounts\/([^/]+)$/)
    return a && a[1] ? <AdminTgAccountPage name={decodeURIComponent(a[1])} /> : <AdminTgAccountsPage />
  }
  if (route === '/__kit' && (import.meta.env.DEV || new URLSearchParams(window.location.search).get('kit') === '1')) return <KitPage />
  const userID = route.match(/^\/admin\/users\/([0-9]+)$/)?.[1]
  if (userID) return <AdminUserPage key={userID} id={userID} />
  switch (route) {
    case '/bots':
      return <BotsPage />
    case '/new':
      return <NewBotPage />
    case '/wallet':
      return <WalletPage />
    case '/purchases':
      return <PurchasesPage />
    case '/advertise':
      return <AdvertisePage />
    case '/admin':
      return <AdminOverviewPage />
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
    case '/admin/topups':
      return <AdminTopupsPage />
    case '/admin/withdrawals':
      return <AdminWithdrawalsPage />
    case '/admin/versions':
      return <AdminVersionsPage />
    case '/admin/ads':
      return <AdsOverviewPage />
    case '/admin/ads/campaigns':
      return <AdsCampaignsPage />
    case '/admin/ads/categories':
      return <AdsCategoriesPage />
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
