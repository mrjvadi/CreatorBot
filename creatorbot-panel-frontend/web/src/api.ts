// Shapes mirror internal/hub (hub.go, console.go) and creator/v1.

export type Config = {
  bot_username: string
  public_url: string
  // lane A: login fallback and top-up address (both optional on the wire)
  hub_bot_username?: string
  login_link?: boolean
  password_login?: boolean
  ton_deposit_address?: string
  // public usernames of the platform's bots; absent when not configured
  wallet_bot_username?: string
  creator_bot_username?: string
  ads_bot_username?: string
}
export type Me = { telegram_id: number; admin: boolean; console: boolean; ads: boolean; tg_accounts?: boolean; baseprog?: boolean }

export type Money = { asset: string; minor: number }
export type Plan = {
  id: string
  title: string
  free: boolean
  price: Money
  term_days: number
  renewable: boolean
  grace_days: number
  version: string
  platform_slots: number
  max_domains?: number
}
export type Product = { id: string; slug: string; title: string; description: string; plans: Plan[] }
export type Catalog = { products: Product[] }

// The instance's latest upgrade attempt (creator/v1 InstanceUpgrade). The
// customer's copy has no reason, phase or rollout id.
export type InstanceUpgrade = { rollout?: string; kind: RolloutKind; state: ItemState; target: string; reason?: string; phase?: string; at: string }

export type Health = 'healthy' | 'starting' | 'unhealthy' | 'stopped' | 'unknown'
export type Instance = {
  id: string
  user: string
  product: string
  product_title: string
  plan: string
  plan_title: string
  free: boolean
  version: string
  plan_version: string
  prev_version?: string
  upgrade?: InstanceUpgrade
  title: string
  username: string
  desired: string
  observed: string
  health: Health
  failure?: string
  expires_at: string
  grace_until: string
  cancelled: boolean
  renewable: boolean
  renewals: number
  price: Money
  platform_slots: number
  server?: string
  created_at: string
  panel: string
  ready: boolean
  public_url?: string
}
export type DomainState = 'pending' | 'verified' | 'active' | 'dangling' | 'removed'
export type Domain = {
  host: string
  instance: string
  kind: 'default' | 'custom'
  state: DomainState
  canonical: boolean
  preferred?: boolean
  txt_name?: string
  txt_value?: string
  target?: string
  failure?: string
  checked_at?: string
  verified_at?: string
  created_at: string
}
export type DomainList = { items: Domain[]; limit?: number; used?: number }
export type InstanceList = { items: Instance[]; total: number }

export type PurchaseState = 'requested' | 'held' | 'provisioning' | 'completed' | 'refused' | 'failed'
export type Purchase = {
  id: string
  kind: 'new' | 'renewal'
  user: string
  plan: string
  plan_title: string
  product: string
  product_title: string
  free: boolean
  price: Money
  state: PurchaseState
  failure?: string
  instance?: string
  title: string
  username: string
  created_at: string
  updated_at: string
}
export type PurchaseList = { items: Purchase[]; total: number }

export type Topup = {
  id: number
  user: string
  amount: Money
  method: string
  reference: string
  memo: string // the transfer comment, "TP-XXXXXXXX" (8 Crockford chars)
  state: 'pending' | 'crediting' | 'approved' | 'rejected'
  note: string
  decided_by?: string
  decided_at: string
  created_at: string
}
// wallet/v1 amounts are {asset, minor:"<string>"} on the wire.
export type WireAmount = { asset: string; minor: string }
export type Balance = { per_asset: WireAmount[]; spendable: WireAmount }
export type Wallet = { balance: Balance; topups: Topup[] }

export type Stats = {
  instances: number
  running: number
  unhealthy: number
  users: number
  purchases_today: number
  purchases_7d: number
  pending_topups: number
  servers: number
  servers_draining: number
  capacity: number
  used: number
}
// ── TON deposits (operator, read only) ─────────────────────────────────────
export type DepositOutcome =
  | 'pending_credit' | 'credited' | 'underpaid' | 'no_memo' | 'unknown_memo' | 'already_decided'
  | 'bounced' | 'aborted' | 'wrong_asset' | 'predates_request' | 'not_final' | 'wallet_refused'
export type Deposit = {
  hash: string
  lt: number
  time: string
  source: string
  amount: Money // TON, nanoton
  comment: string
  topup_id?: number
  memo?: string
  outcome: DepositOutcome
  detail: string
  created_at: string
  resolved_at: string
}
export type ReconcileStatus = 'ok' | 'surplus' | 'lagging' | 'shortfall' | 'error'
// Every amount is nanoton.
export type Reconcile = {
  at: string
  on_chain: number
  credited: number
  unmatched: number
  difference: number
  shortfall: number
  tolerance: number
  status: ReconcileStatus
  detail?: string
}
export type DepositList = { items: Deposit[]; total: number; reconcile?: Reconcile; watching: boolean }

// ── withdrawals (operator; wallet/v1) ──────────────────────────────────────
export type WithdrawStatus = 'pending' | 'processing' | 'sent' | 'rejected' | 'cancelled'
export type Withdrawal = {
  id: number
  telegram_id: number
  status: WithdrawStatus
  amount: WireAmount
  fee: WireAmount
  payout: WireAmount // what the operator sends on-chain
  address: string
  memo?: string
  claimed_by?: string
  claimed_at?: string
  tx_hash?: string
  reject_reason?: string
  decided_by?: string
  decided_at?: string
  created_at: string
}
export type WithdrawalPage = { items: Withdrawal[]; next_before?: number }
export type WithdrawCounts = { pending: number; processing: number; sent: number; rejected: number; rejected_more: boolean; cancelled: number; cancelled_more: boolean }
export type WithdrawTotals = { pending_count: number; processing_count: number; sent_count: number }
export type StatementEntry = { seq: number; reason: string; amount: WireAmount; balance_after: WireAmount; counterparty?: string; at: string }

export type ServerRole = 'general' | 'free' | 'paid' | 'backup'
export type Server = { role?: ServerRole; agent_capacity?: number; id: string; region: string; capacity: number; used: number; memory_free_mb: number; draining: boolean; placement_paused?: boolean; last_seen: string }

// ── ads ────────────────────────────────────────────────────────────────────
export type Category = { id: string; title: string; description: string; rate_bps: number; archived: boolean; instances?: number }
export type CampaignState = 'pending' | 'active' | 'paused' | 'rejected' | 'exhausted' | 'deleted'
export type Campaign = {
  id: number
  chat_id: number
  title: string
  join_url: string
  price_per_member: Money
  main: boolean
  advertiser?: string
  state: CampaignState
  budget: Money
  spent: Money
  refunded: Money
  note?: string
  members?: number
  joined?: number
  created_at: string
}
export type Tier = { min_stay_s: number; share_bps: number }
export type AdsSettings = { fee_bps: number; free_share_bps: number; hold_below: number; tiers: Tier[]; asset: string }
export type Settlement = { id: number; day: string; instance: string; owner: string; members: number; gross: Money; fee: Money; net: Money; state: 'pending' | 'paid' | 'held' | 'voided'; at: string; score: number; reasons?: string[] }
export type AdsStats = { campaigns: number; categories: number; bots: number; inside: number; joined_today: number; paid_total: Money; fee_total: Money; pending_payout: Money; held: number }
export type AdsInstance = { instance: string; category: string; rate_bps: number; free: boolean; share_bps: number; trust?: number; trust_label?: string; trust_reasons?: string[]; trusted_at?: string; joined: number; inside: number; earned_total: Money; accrued: Money }

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
    public code = '',
    public reason = '',
  ) {
    super(message)
  }
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    credentials: 'same-origin',
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (res.status === 204) return undefined as T
  const text = await res.text()
  let data: unknown = null
  try {
    data = text ? JSON.parse(text) : null
  } catch {
    // not JSON: the status is the message
  }
  if (!res.ok) {
    const d = (data ?? {}) as Record<string, unknown>
    const msg = typeof d.error === 'string' ? d.error : 'Request failed ({status})'.replace('{status}', String(res.status))
    throw new ApiError(res.status, msg, typeof d.code === 'string' ? d.code : '', typeof d.reason === 'string' ? d.reason : '')
  }
  return data as T
}

// A key per form submission: creator dedupes on it, so a retry after a lost
// answer does not buy twice. Random is fine because the key lives for one
// form, and the form keeps it across retries.
export function formKey(): string {
  const b = new Uint8Array(12)
  crypto.getRandomValues(b)
  return Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
}

type BaseProgCatalog = {
  items: { name: string; version: string; instances: number; endpoints: string[] }[]
  state: 'available' | 'unavailable' | 'disabled'
  admin_url?: string
}
export const adminBaseProg = {
  services: () => call<BaseProgCatalog>('GET', '/api/admin/baseprog/services'),
}

export const api = {
  config: () => call<Config>('GET', '/api/config'),
  me: () => call<Me>('GET', '/api/me'),
  logout: () => call<void>('POST', '/api/logout'),

  catalog: () => call<Catalog>('GET', '/api/catalog'),
  instances: () => call<InstanceList>('GET', '/api/instances'),
  instance: (id: string) => call<Instance>('GET', `/api/instances/${encodeURIComponent(id)}`),
  create: (plan: string, title: string, bot_token: string, key: string) => call<Purchase>('POST', '/api/instances', { plan, title, bot_token, key }),
  renew: (id: string, key: string) => call<Purchase>('POST', `/api/instances/${encodeURIComponent(id)}/renew`, { key }),
  // lane A: automatic renewal. The reply is the instance as the console shows it.
  renewalCancel: (id: string) => call<Instance>('POST', `/api/instances/${encodeURIComponent(id)}/renewal/cancel`, {}),
  renewalResume: (id: string) => call<Instance>('POST', `/api/instances/${encodeURIComponent(id)}/renewal/resume`, {}),
  domains: (id: string) => call<DomainList>('GET', `/api/bots/${encodeURIComponent(id)}/domains`),
  addDomain: (id: string, host: string) => call<Domain>('POST', `/api/bots/${encodeURIComponent(id)}/domains`, { host }),
  verifyDomain: (id: string, host: string) => call<Domain>('POST', `/api/bots/${encodeURIComponent(id)}/domains/${encodeURIComponent(host)}/verify`, {}),
  makeMainDomain: (id: string, host: string) => call<Domain>('POST', `/api/bots/${encodeURIComponent(id)}/domains/${encodeURIComponent(host)}/main`, {}),
  removeDomain: (id: string, host: string) => call<Domain>('DELETE', `/api/bots/${encodeURIComponent(id)}/domains/${encodeURIComponent(host)}`),
  purchases: () => call<PurchaseList>('GET', '/api/purchases'),
  wallet: () => call<Wallet>('GET', '/api/wallet'),
  walletStatement: (limit = 10) => call<{ entries: StatementEntry[] }>('GET', `/api/wallet/statement?limit=${limit}`),
  topup: (asset: string, minor: number, method: string, reference: string) => call<Topup>('POST', '/api/wallet/topup', { asset, minor, method, reference }),

  ads: {
    categories: () => call<{ items: Category[] }>('GET', '/api/ads/categories'),
    instance: (id: string) => call<AdsInstance>('GET', `/api/instances/${encodeURIComponent(id)}/ads`),
    // The advertiser's side. Keys make a retried create or fund do one thing.
    campaigns: () => call<{ items: Campaign[] }>('GET', '/api/ads/campaigns'),
    create: (c: { chat_id: number; title: string; join_url: string; price_per_member: Money; key: string }) => call<Campaign>('POST', '/api/ads/campaigns', c),
    fund: (id: number, amount: Money, key: string) => call<Campaign>('POST', `/api/ads/campaigns/${id}/fund`, { amount, key }),
    pause: (id: number) => call<Campaign>('POST', `/api/ads/campaigns/${id}/pause`, {}),
    remove: (id: number) => call<Campaign>('POST', `/api/ads/campaigns/${id}/delete`, {}),
    settlements: (id: string) => call<{ items: Settlement[] }>('GET', `/api/instances/${encodeURIComponent(id)}/settlements`),
  },
  adminAds: {
    stats: () => call<AdsStats>('GET', '/api/admin/ads/stats'),
    campaigns: () => call<{ items: Campaign[] }>('GET', '/api/admin/ads/campaigns'),
    saveCampaign: (c: Partial<Campaign>) => call<Campaign>('POST', '/api/admin/ads/campaigns', c),
    decide: (id: number, approve: boolean, note = '') => call<Campaign>('POST', `/api/admin/ads/campaigns/${id}/decide`, { approve, note }),
    pause: (id: number) => call<Campaign>('POST', `/api/admin/ads/campaigns/${id}/pause`, {}),
    remove: (id: number) => call<Campaign>('POST', `/api/admin/ads/campaigns/${id}/delete`, {}),
    saveCategory: (c: Category) => call<Category>('POST', '/api/admin/ads/categories', c),
    settings: () => call<AdsSettings>('GET', '/api/admin/ads/settings'),
    saveSettings: (s: AdsSettings) => call<AdsSettings>('POST', '/api/admin/ads/settings', s),
    settlements: (instance = '') => call<{ items: Settlement[] }>('GET', `/api/admin/ads/settlements?instance=${encodeURIComponent(instance)}`),
    settle: () => call<{ settlements: number; held: number; paid_minor: number; fee_minor: number }>('POST', '/api/admin/ads/settle', {}),
    release: (id: number) => call<Settlement>('POST', `/api/admin/ads/settlements/${id}/release`, {}),
    void: (id: number) => call<Settlement>('POST', `/api/admin/ads/settlements/${id}/void`, {}),
    setCategory: (id: string, category: string) => call<AdsInstance>('POST', `/api/admin/instances/${encodeURIComponent(id)}/category`, { category }),
  },
  admin: {
    stats: () => call<Stats>('GET', '/api/admin/stats'),
    instances: (limit = 50, offset = 0) => call<InstanceList>('GET', `/api/admin/instances?limit=${limit}&offset=${offset}`),
    purchases: (limit = 50, offset = 0) => call<PurchaseList>('GET', `/api/admin/purchases?limit=${limit}&offset=${offset}`),
    servers: () => call<{ items: Server[] }>('GET', '/api/admin/servers'),
    setServerPlacement: (id: string, policy: { paused?: boolean; capacity?: number; role?: ServerRole; reason: string }) =>
      call<{ saved: boolean }>('POST', `/api/admin/servers/${encodeURIComponent(id)}/placement`, policy),
    topups: (pending: boolean) => call<{ items: Topup[] }>('GET', `/api/admin/topups?pending=${pending ? 1 : 0}`),
    decide: (id: number, approve: boolean, note: string) => call<Topup>('POST', `/api/admin/topups/${id}`, { approve, note }),
    slots: (id: string, slots: number) => call<Instance>('POST', `/api/admin/instances/${encodeURIComponent(id)}/slots`, { slots }),
  },
}

// ── lane B: operator lists with search, state filter and paging ────────────
export type AdminListQuery = { q?: string; server?: string; status?: string; limit?: number; offset?: number }
function qs(o: AdminListQuery): string {
  const p = new URLSearchParams()
  if (o.q) p.set('q', o.q)
  if (o.server) p.set('server', o.server)
  if (o.status) p.set('status', o.status)
  p.set('limit', String(o.limit ?? 50))
  p.set('offset', String(o.offset ?? 0))
  return p.toString()
}
// The hub makes the idempotency key and names the operator from the session;
// nothing about who or which key is sent from here.
export const adminWithdrawals = {
  list: (status: WithdrawStatus, before = 0, limit = 50) => call<WithdrawalPage>('GET', `/api/admin/withdrawals?status=${status}&limit=${limit}${before ? `&before=${before}` : ''}`),
  counts: () => call<WithdrawCounts>('GET', '/api/admin/withdrawals/counts'),
  totals: () => call<WithdrawTotals>('GET', '/api/admin/withdrawals/totals'),
  claim: (id: number) => call<{ withdrawal: Withdrawal; replayed: boolean }>('POST', `/api/admin/withdrawals/${id}/claim`, {}),
  approve: (id: number, tx_hash: string) => call<{ withdrawal: Withdrawal }>('POST', `/api/admin/withdrawals/${id}/decide`, { decision: 'approve', tx_hash }),
  reject: (id: number, reason: string) => call<{ withdrawal: Withdrawal }>('POST', `/api/admin/withdrawals/${id}/decide`, { decision: 'reject', reason }),
  statement: (telegramId: number, limit = 10) => call<{ entries: StatementEntry[] }>('GET', `/api/admin/users/${telegramId}/statement?limit=${limit}`),
}

export const adminLists = {
  instances: (o: AdminListQuery) => call<InstanceList>('GET', `/api/admin/instances?${qs(o)}`),
  purchases: (o: AdminListQuery) => call<PurchaseList>('GET', `/api/admin/purchases?${qs(o)}`),
  topups: (o: AdminListQuery) => call<{ items: Topup[]; total?: number }>('GET', `/api/admin/topups?${qs(o)}`),
  deposits: (o: AdminListQuery) => call<DepositList>('GET', `/api/admin/deposits?${qs(o)}`),
}

// ── Telegram user accounts (tgagent; owner only) ───────────────────────────
// Secrets (api_hash, phone, code, password) are only ever sent in a POST body
// and are not kept: callers hold them in component state for one step.
export type TgAccount = {
  name: string
  display?: string
  username?: string
  logged_in: boolean
  connected: boolean
  login_in_progress?: boolean
  last_used?: string
  flood_until?: string
  proxy_set: boolean
  callers: string[]
}
export type TgAccountDetail = { account: TgAccount; proxy?: string }
export type TgTest = { ok: boolean; user_id?: number; username?: string; name?: string; duration_ms: number }
export type TgPolicy = { write_allow: string[]; callers: string[]; max_new_recipients_per_day: number; flood_wait_cap_seconds: number }
export type TgPolicyReply = { policy: TgPolicy; is_default: boolean }
export type TgAuditEntry = { time: string; tool: string; peer?: string; message_id?: number; caller?: string; actor?: number; outcome: string; duration_ms: number }
export type TgAuditPage = { entries: TgAuditEntry[]; next_offset?: number }
export type TgStep = 'phone' | 'code' | 'password' | 'qr' | 'done' | 'cancelled'
export type TgStepError = { reason: string; message: string; retry_after_seconds?: number; fatal?: boolean }
export type TgLogin = { flow_id: string; name: string; step: TgStep; qr_url?: string; display?: string; error?: TgStepError }

const TG = '/api/admin/tg-accounts'
export const tgAccounts = {
  list: () => call<{ accounts: TgAccount[] }>('GET', TG),
  one: (name: string) => call<TgAccountDetail>('GET', `${TG}/${encodeURIComponent(name)}`),
  test: (name: string) => call<TgTest>('POST', `${TG}/${encodeURIComponent(name)}/test`, {}),
  remove: (name: string, confirm: string, local_only: boolean) => call<{ removed: boolean }>('POST', `${TG}/${encodeURIComponent(name)}/remove`, { confirm, local_only }),
  policy: (name: string) => call<TgPolicyReply>('GET', `${TG}/${encodeURIComponent(name)}/policy`),
  setPolicy: (name: string, p: TgPolicy) => call<TgPolicyReply>('POST', `${TG}/${encodeURIComponent(name)}/policy`, p),
  audit: (name: string, offset = 0, limit = 50) => call<TgAuditPage>('GET', `${TG}/${encodeURIComponent(name)}/audit?limit=${limit}&offset=${offset}`),
  start: (b: { name: string; api_id: number; api_hash: string; proxy?: string; method: 'phone' | 'qr' }) => call<TgLogin>('POST', `${TG}/login/start`, b),
  phone: (flow_id: string, phone: string) => call<TgLogin>('POST', `${TG}/login/phone`, { flow_id, phone }),
  code: (flow_id: string, code: string) => call<TgLogin>('POST', `${TG}/login/code`, { flow_id, code }),
  password: (flow_id: string, password: string) => call<TgLogin>('POST', `${TG}/login/password`, { flow_id, password }),
  qr: (flow_id: string) => call<TgLogin>('POST', `${TG}/login/qr`, { flow_id }),
  cancel: (flow_id: string) => call<TgLogin>('POST', `${TG}/login/cancel`, { flow_id }),
  // Used while the page unloads: keepalive lets the request outlive the page.
  cancelOnUnload: (flow_id: string) => {
    void fetch(`${TG}/login/cancel`, { method: 'POST', credentials: 'same-origin', keepalive: true, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ flow_id }) }).catch(() => {})
  },
}

// ── version upgrades (operator; creator/v1 rollout.go) ─────────────────────
// The hub names the operator from the session and makes the idempotency key
// from (operator, request, intent). The page only supplies an `intent` nonce
// that it makes once per open dialog.
export type RolloutKind = 'fleet' | 'single' | 'renewal' | 'rollback'
export type RolloutState = 'running' | 'paused' | 'completed' | 'aborted' | 'stopped'
export type ItemState = 'pending' | 'upgrading' | 'done' | 'rolled_back' | 'failed' | 'skipped'
export type MigrationState = '' | 'pending' | 'running' | 'succeeded' | 'failed'
export type VersionServer = { server: string; has_image: boolean; migration?: MigrationState; reason?: string }
export type VersionInfo = {
  id: string
  version: string
  released: boolean
  latest: boolean
  artifact_ref: string
  rollback_floor?: string
  created_at: string
  instances: number
  running: number
  servers?: VersionServer[]
}
export type ProductVersions = { product: string; product_title: string; migrates: boolean; versions: VersionInfo[]; active_rollout?: string; behind: number }
export type RolloutCounts = { total: number; pending: number; upgrading: number; done: number; rolled_back: number; failed: number; skipped: number }
export type Rollout = {
  id: string
  kind: RolloutKind
  product: string
  product_title: string
  from_version?: string
  to_version: string
  batch_size: number
  state: RolloutState
  paused_by?: 'operator' | 'failure'
  pause_note?: string
  counts: RolloutCounts
  allow_downgrade?: boolean
  include_grace: boolean
  created_by: string
  created_at: string
  updated_at: string
  finished_at?: string
}
export type RolloutItem = {
  instance: string
  title: string
  username: string
  server: string
  from_version: string
  to_version: string
  state: ItemState
  reason?: string
  attempt: number
  phase?: string
  started_at?: string
  finished_at?: string
}
export type RolloutDetail = { rollout: Rollout; items: RolloutItem[]; items_total: number }
export type StartRolloutBody = { product: string; from_version?: string; to_version: string; batch_size: number; include_grace: boolean; intent: string }

// A fresh nonce per open dialog: a double click or a retry inside the dialog
// replays on creator; a new dialog is a new intent.
export function newIntent(): string {
  const c = globalThis.crypto
  if (c && 'randomUUID' in c) return c.randomUUID()
  return Math.random().toString(36).slice(2) + Date.now().toString(36)
}

export const adminVersions = {
  list: () => call<{ items: ProductVersions[] }>('GET', '/api/admin/versions'),
  prepare: (product: string, version: string) => call<{ product: string; version: string; servers: VersionServer[] }>('POST', '/api/admin/versions/prepare', { product, version }),
  rollouts: (o: { product?: string; instance?: string; state?: string; limit?: number; offset?: number }) => {
    const p = new URLSearchParams()
    if (o.product) p.set('product', o.product)
    if (o.instance) p.set('instance', o.instance)
    if (o.state) p.set('state', o.state)
    p.set('limit', String(o.limit ?? 20))
    p.set('offset', String(o.offset ?? 0))
    return call<{ items: Rollout[]; total: number }>('GET', `/api/admin/rollouts?${p}`)
  },
  rollout: (id: string, itemState = '', limit = 100, offset = 0) =>
    call<RolloutDetail>('GET', `/api/admin/rollouts/${encodeURIComponent(id)}?limit=${limit}&offset=${offset}${itemState ? `&item_state=${itemState}` : ''}`),
  start: (b: StartRolloutBody) => call<Rollout>('POST', '/api/admin/rollouts', b),
  act: (id: string, action: 'pause' | 'resume' | 'abort', note = '') => call<Rollout>('POST', `/api/admin/rollouts/${encodeURIComponent(id)}/${action}`, { note }),
  upgrade: (instance: string, to_version: string, intent: string, allow_downgrade = false) =>
    call<Rollout>('POST', `/api/admin/instances/${encodeURIComponent(instance)}/upgrade`, { to_version, allow_downgrade, intent }),
  rollback: (instance: string, intent: string) => call<Rollout>('POST', `/api/admin/instances/${encodeURIComponent(instance)}/rollback`, { intent }),
}

export type AdminUser = { user: string; first_activity: string; last_activity: string }
export type AdminUserDetail = AdminUser & {
  instances: { items: Instance[]; total: number }
  balance?: Balance
  can_open_panel: boolean
}
export type UserCredit = { amount_ton: string; reason: string; key: string }

export const adminUsers = {
  list: (q: string, limit: number, offset: number) =>
    call<{ items: AdminUser[]; total: number }>('GET', '/api/admin/users?' + new URLSearchParams({ q, limit: String(limit), offset: String(offset) })),
  detail: (id: string) => call<AdminUserDetail>('GET', `/api/admin/users/${encodeURIComponent(id)}`),
  credit: (id: string, body: UserCredit) =>
    call<{ credited_at: string }>('POST', `/api/admin/users/${encodeURIComponent(id)}/credit`, body),
  openPanel: (id: string, instance: string, reason: string) =>
    call<{ panel: string }>('POST', `/api/admin/users/${encodeURIComponent(id)}/bots/${encodeURIComponent(instance)}/panel`, { reason }),
}
