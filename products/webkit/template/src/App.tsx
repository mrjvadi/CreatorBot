import { Bot } from 'lucide-react'
import { createApp } from '@kit/app'
import { api, type Me, type Perms } from './api'
import { useAlerts } from './alerts'
import { DashboardPage } from './pages/dashboard/Dashboard'
import { allowed, findRoute, navActive, navRoutes, routes } from './routes'

export const { App, useMe } = createApp<Me, keyof Perms>({
  name: 'Product', // dictionary key: shown in the brand and the document title
  brandIcon: Bot,
  storageKey: 'product', // localStorage prefix; unique per product
  loadMe: () => api.me(),
  routes: { routes, navRoutes, findRoute, navActive, allowed },
  Dashboard: DashboardPage,
  groups: [],
  useAlerts,
  loadRecords: async () => [],
  actions: () => [],
})
