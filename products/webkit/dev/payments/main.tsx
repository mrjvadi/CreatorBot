// The three payment pages in a real panel frame, against mock.ts.
// ?theme=dark&lang=en&perms=view&scenario=empty|error|slow (see README.md).
import { CreditCard, LayoutDashboard, MessageSquareText, ReceiptText } from 'lucide-react'
import { mount } from '@kit/boot'
import { createApi, type Call } from '@kit/api'
import { createApp } from '@kit/app'
import { DepositsPage, MethodsPage, PaymentsPage, type PayPerms } from '@kit/payments'
import { createRoutes, type PageRoute } from '@kit/routes'

const query = new URLSearchParams(window.location.search)
const only = query.get('perms')
const perms: PayPerms = only === 'view' ? { view: true, review: false, manage: false } : only === 'none' ? { view: false, review: false, manage: false } : { view: true, review: true, manage: true }

const api = createApi()
const scenario = query.get('scenario') ?? ''
const call: Call = (method, path, body) => api.call(method, path + (path.includes('?') ? '&' : '?') + 'scenario=' + scenario, body)
const receiptSrc = (p: { id: number }) => `api/receipt/${p.id}`

const page = (route: PageRoute): PageRoute => route
const methods = <MethodsPage call={call} perms={perms} />
const routes = createRoutes<string>({
  './a': page({ path: '/', nav: { label: 'Dashboard', icon: LayoutDashboard, order: 10, phone: true }, element: () => methods }),
  './b': page({ path: '/payment-methods', nav: { label: 'Payment methods', icon: CreditCard, order: 20, phone: true }, element: () => methods }),
  './c': page({ match: /^\/payment-methods\/([a-z0-9_]+)$/, element: ([kind]) => <MethodsPage call={call} perms={perms} kind={kind} /> }),
  './d': page({ path: '/payments', nav: { label: 'Payments', icon: ReceiptText, order: 30, phone: true }, element: () => <PaymentsPage call={call} perms={perms} receiptSrc={receiptSrc} /> }),
  './e': page({ path: '/deposits', nav: { label: 'Bank SMS deposits', icon: MessageSquareText, order: 40, phone: true }, element: () => <DepositsPage call={call} perms={perms} /> }),
})

const { App } = createApp<{ telegram_id: number; owner: boolean; instance: string; bot_username: string; perms: Record<string, boolean> }, string>({
  name: 'Shop bot',
  brandIcon: CreditCard,
  storageKey: 'pay-harness',
  loadMe: async () => ({ telegram_id: 111222333, owner: true, instance: 'shop1', bot_username: 'my_shop_bot', perms: {} }),
  routes,
  Dashboard: () => methods,
  groups: [],
  useAlerts: () => ({ alerts: [], badges: {} }),
  loadRecords: async () => [],
  actions: () => [],
})

mount(App)
