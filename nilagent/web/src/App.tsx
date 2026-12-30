import { Bot, LayoutGrid } from 'lucide-react'
import { createApp } from '@kit/app'
import { me, type Me } from './api'
import { ButtonsPage } from './pages/buttons/route'
import { allowed, findRoute, navActive, navRoutes, routes } from './routes'

export const { App, useMe } = createApp<Me, never>({
  name: 'Nil',
  brandIcon: Bot,
  storageKey: 'nilagent',
  loadMe: me,
  routes: { routes, navRoutes, findRoute, navActive, allowed },
  Dashboard: ButtonsPage,
  groups: [],
  useAlerts: () => ({ alerts: [], badges: {} }),
  loadRecords: async () => [],
  actions: (_me, t) => [{ id: 'platform', label: t('Platform bots'), icon: LayoutGrid, run: () => (window.location.href = '/#/admin/platform-bots') }],
})
