import type { Me } from './api'

// What each operator page needs. The server enforces this on every request;
// here it only decides what to show.
const PAGES: [string, string][] = [
  ['/admin/access', 'admins'],
  ['/admin/audit', 'admins'],
  ['/admin/platform-bots', 'owner'],
  ['/admin/agent', 'owner'],
  ['/admin/member-bots', 'owner'],
  ['/admin/bot-tokens', 'owner'],
  ['/admin/tg-', 'owner'],
  ['/admin/ai', 'owner'],
  ['/admin/reports', 'finance_view'],
  ['/admin/purchases', 'finance_view'],
  ['/admin/finance', 'finance_view'],
  ['/admin/topups', 'finance_view'],
  ['/admin/withdrawals', 'finance_view'],
  ['/admin/ads/settlements', 'finance_view'],
  ['/admin/ads', 'ads'],
  ['/admin/users', 'users'],
  ['/admin/instances', 'bots'],
  ['/admin/servers', 'servers'],
  ['/admin/edges', 'servers'],
  ['/admin/monitor', 'monitoring'],
  ['/admin/catalog', 'versions'],
  ['/admin/versions', 'versions'],
  ['/admin/archive', 'monitoring'],
  ['/admin/baseprog', 'monitoring'],
  ['/admin', 'view'],
]

// An older hub sends no permissions; its admins hold everything.
export function can(me: Me | null | undefined, permission: string): boolean {
  if (!me?.admin) return false
  return !me.permissions || me.permissions.includes(permission)
}

export function canOpen(me: Me | null | undefined, route: string): boolean {
  const page = PAGES.find(([prefix]) => route.startsWith(prefix))
  return can(me, page ? page[1] : 'owner')
}

export const PERMISSIONS: Record<string, { label: string; what: string }> = {
  view: { label: 'Dashboards', what: 'The platform overview page' },
  users: { label: 'Users', what: 'Users, their bots, notes and read-only visits of their panels' },
  bots: { label: 'Bots', what: 'Customers’ bots and their free places' },
  ads: { label: 'Ads', what: 'Campaigns, publishers, prices and bans' },
  finance_view: { label: 'Finance, read only', what: 'Balances, the ledger, deposits and requests; no decisions' },
  versions: { label: 'Store and versions', what: 'Products, plans, releases and rollouts' },
  servers: { label: 'Servers', what: 'Servers and where bots are placed' },
  monitoring: { label: 'Monitoring', what: 'Services, the shared archive and baseProg' },
  admins: { label: 'Panel admins', what: 'This page and the audit log; only permissions they hold themselves' },
}
