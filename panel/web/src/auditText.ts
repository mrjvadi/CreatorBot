// Turns one audit line into words for a person: what it was done to, what
// changed and how it ended.
import { PERMISSIONS } from './access'
import type { AuditEntry } from './accessApi'
import { amount } from './lib'

type T = (key: string, vars?: Record<string, string | number>) => string
export type Outcome = { tone: 'ok' | 'danger' | 'warn' | 'neutral'; label: string; why?: string }
export type Target = { label: string; to?: string }

const REFUSALS: Record<string, string> = {
  refunds_off: 'Refunds are turned off',
  not_refundable: 'This transaction cannot be refunded',
  over_refund: 'More than what is left',
  over_refund_cap: 'Above the refund cap',
  insufficient_funds: 'The platform’s revenue balance is too low',
  key_reused: 'The key was used for another refund',
}

export function outcome(x: AuditEntry, t: T): Outcome {
  const a = x.after ?? {}
  if (x.action === 'refund.requested') return { tone: 'neutral', label: t('Asked') }
  if (x.action === 'refund.result') {
    if (a.ok === true) return { tone: 'ok', label: t('Done'), why: t(a.replayed ? 'The money was already paid back by the same request' : 'The money moved back to the payer') }
    const known = REFUSALS[String(a.refusal ?? '')]
    if (known) return { tone: 'danger', label: t('Request refused'), why: t(known) }
    return { tone: 'warn', label: t('No reply came'), why: t('It may or may not have been done; check the transaction') }
  }
  // Nil records a restart it tried, whether or not it worked.
  if (x.action === 'nil.bot.restart' && a.done !== true) return { tone: 'danger', label: t('Failed'), why: t('The bot could not be restarted') }
  if (a.reached === false) return { tone: 'warn', label: t('No reply came') }
  if (a.accepted === false) return { tone: 'danger', label: t('Request refused'), why: t('The bot could not be restarted') }
  const status = Number(a.status ?? 200)
  if (status === 401 || status === 403) return { tone: 'danger', label: t('Request refused'), why: t('No permission') }
  if (status >= 400) return { tone: 'danger', label: t('Failed') }
  return { tone: 'ok', label: t('Done') }
}

// The word before an id in a route, and the page that shows such a thing.
const NOUNS: Record<string, [string, ((id: string) => string)?]> = {
  users: ['User {id}', (id) => `/admin/users/${id}`],
  instances: ['Bot {id}', (id) => `/admin/instances?q=${id}`],
  bots: ['Bot {id}', (id) => `/admin/instances?q=${id}`],
  ledger: ['Transaction {id}', (id) => `/admin/finance/ledger?tx=${id}`],
  topups: ['Top-up request {id}', () => '/admin/topups'],
  withdrawals: ['Withdrawal {id}', () => '/admin/withdrawals'],
  versions: ['Version {id}', () => '/admin/versions'],
  rollouts: ['Rollout {id}', () => '/admin/versions'],
  plans: ['Plan {id}', () => '/admin/catalog'],
  servers: ['Server {id}', () => '/admin/servers'],
  campaigns: ['Campaign {id}', () => '/admin/ads'],
  publishers: ['Publisher {id}'],
  settlements: ['Payout {id}', () => '/admin/ads/settlements'],
  reports: ['Report {id}'],
  items: ['Archive item {id}', () => '/admin/archive'],
  reviews: ['Review {id}', () => '/admin/archive'],
  sources: ['Source {id}', () => '/admin/archive'],
  'tg-accounts': ['Telegram account {id}', () => '/admin/tg-accounts'],
  'tg-tags': ['Tag {id}', () => '/admin/tg-accounts'],
  alerts: ['Alert {id}', () => '/admin/monitor/alerts'],
  errors: ['Error {id}', () => '/admin/monitor/errors'],
  services: ['Service {id}'],
  switches: ['Switch {id}'],
  'platform-bots': ['Platform bot {id}', () => '/admin/platform-bots'],
}

function named(noun: string, id: string, t: T): Target | null {
  const n = NOUNS[noun]
  if (!n || !id) return null
  const short = id.length > 14 ? id.slice(0, 8) + '…' : id
  return { label: t(n[0], { id: short }), to: n[1]?.(encodeURIComponent(id)) }
}

export function target(x: AuditEntry, t: T): Target | null {
  const raw = x.target ?? ''
  if (raw.startsWith('user:')) return named('users', raw.slice(5), t)
  if (x.action.startsWith('refund.')) return named('ledger', raw, t)
  if (x.action === 'bot.restart' || x.action === 'nil.bot.restart') return named('instances', raw, t)
  // A route: the first {name} in it is what was acted on.
  const pattern = x.action.slice(x.action.indexOf('/')).split('/')
  const i = pattern.findIndex((p) => p.startsWith('{'))
  return i < 1 ? null : named(pattern[i - 1]!, raw.split('/')[i] ?? '', t)
}

const FIELDS: [string, string][] = [
  ['reason', 'Reason: {v}'], ['note', 'Note: {v}'], ['capacity', 'Capacity: {v}'], ['role', 'Role: {v}'], ['tags', 'Tags: {v}'],
  ['state', 'State: {v}'], ['label', 'Label: {v}'], ['kind', 'Kind: {v}'], ['action', 'Action: {v}'], ['slots', 'Free places: {v}'],
  ['category', 'Category: {v}'], ['hours', 'Hours: {v}'], ['chats', 'Chats: {v}'], ['allowed', 'Allowed: {v}'],
  ['paused', 'Paused: {v}'], ['enabled', 'Enabled: {v}'], ['visible', 'Visible: {v}'],
  ['private', 'Private: {v}'], ['public', 'Public for customers: {v}'],
]

const nano = (ton: unknown) => Math.round(Number(ton) * 1e9)
const ton = (v: unknown) => (Number.isFinite(Number(v)) ? amount(nano(v)) : String(v))

function accessChanges(x: AuditEntry, t: T): string[] {
  const state = (v?: Record<string, unknown>) => ({ admin: v?.admin === true, perms: Array.isArray(v?.permissions) ? (v.permissions as string[]) : [] })
  const was = state(x.before)
  const is = state(x.after)
  const list = (p: string[]) => p.map((k) => t(PERMISSIONS[k]?.label ?? k)).join('، ')
  const added = is.perms.filter((p) => !was.perms.includes(p))
  const removed = was.perms.filter((p) => !is.perms.includes(p))
  const out: string[] = []
  if (is.admin && !was.admin) out.push(t('Added as an admin'))
  if (!is.admin && was.admin) out.push(t('Removed from the admins'))
  if (added.length) out.push(t('Access: {list} added', { list: list(added) }))
  if (removed.length) out.push(t('Access: {list} removed', { list: list(removed) }))
  return out.length ? out : [t('Access unchanged')]
}

export function changes(x: AuditEntry, t: T): string[] {
  if (x.action === 'access.set') return accessChanges(x, t)
  const a = x.after ?? {}
  const out: string[] = []
  if (a.amount_ton !== undefined) out.push(t('Amount: {v} TON', { v: ton(a.amount_ton) }))
  if (x.before?.refunded_ton !== undefined) out.push(t('Refunded before: {v} TON', { v: ton(x.before.refunded_ton) }))
  if (x.before?.available_ton !== undefined) out.push(t('Could be refunded: {v} TON', { v: ton(x.before.available_ton) }))
  const decision = a.decision ?? (typeof a.approve === 'boolean' ? (a.approve ? 'approve' : 'reject') : undefined)
  if (decision !== undefined) out.push(t('Decision: {v}', { v: decision === 'approve' ? t('Approval') : decision === 'reject' ? t('Rejection') : String(decision) }))
  for (const [key, text] of FIELDS) {
    const v = a[key]
    if (v === undefined || v === '') continue
    out.push(t(text, { v: typeof v === 'boolean' ? t(v ? 'yes' : 'no') : Array.isArray(v) ? v.join('، ') : String(v) }))
  }
  return out
}
