// Channel and group publishers, the platform-wide verification and the audit
// log, as the hub serves them (internal/hub/publishers.go). Shapes mirror
// platform-contracts/ads/v1 and publisher/v1.
import { call, type Money } from './api'

export type ChatKind = 'channel' | 'group'
export type ChatState = 'measuring' | 'review' | 'active' | 'disabled' | 'banned' | 'suspicious'
export type Approval = 'manual' | 'auto'
// Days is a weekday mask (bit 0 = Sunday); From and To are minutes after midnight, Tehran time.
export type Window = { days: number; from: number; to: number }
export type Label = 'trusted' | 'normal' | 'suspicious' | 'high_risk'

export type PubChat = {
  id: number
  kind: ChatKind
  title: string
  username?: string
  owner: number
  members: number
  state: ChatState
  rate: Money
  tier?: string
  score: number
  q: number
  approval: Approval
  windows?: Window[]
  daily_cap: number
  bot: string
}
export type PubChatRow = { chat: PubChat; earned: Money; joins: number; q_trend?: number[] }
export type PubChatList = { items: PubChatRow[]; total: number; next?: string }
export type ScoreDay = { day: string; score: number; label: Label; q: number }
export type PubChatDetail = { chat: PubChat; earned: Money; pending: Money; posts: number; joins: number; voided: number; history?: ScoreDay[] }
export type PubUpdate = { rate?: Money; tier?: string; enabled?: boolean; daily_cap?: number }
export type GroupTier = { key: string; title: string; min_score: number; rate: Money }
export type GroupTierTable = { tiers: GroupTier[] }
export type BanTarget = 'user' | 'chat'
export type Ban = { target: BanTarget; id: number; by: string; reason?: string; at: string; active: boolean; lifted_by?: string; lifted_at?: string; voided?: number }
export type Reason = { key: string; value: number; points: number }
export type JoinSample = { user: number; source: string; campaign: number; posted_at?: string; clicked_at: string; delay_s: number; left?: boolean; void_reason?: string }
export type SourceVerification = { source: string; kind: string; score: number; label: Label; q: number; reasons: Reason[]; history: ScoreDay[]; recent: JoinSample[]; banned?: boolean }
export type UserVerification = { user: number; score: number; label: Label; reasons: Reason[]; recent: JoinSample[]; banned: boolean; joins: number; voided: number }

export type AuditBy = 'campaign' | 'chat' | 'user'
export type AuditEvent = { id: number; at: string; kind: string; actor: string; campaign?: number; chat?: number; user?: number; source?: string; amount?: Money; wallet_key?: string; detail?: string }
export type AuditPage = { items: AuditEvent[]; next?: string }
export type AuditQuery = { by: AuditBy; id: number; kinds?: string[]; from?: string; to?: string; cursor?: string; limit?: number }

export type MyChat = {
  id: number
  kind: ChatKind
  title: string
  username?: string
  members: number
  state: string
  approval: Approval
  windows?: Window[]
  daily_cap: number
  max_cap: number
  earned: Money
  pending: Money
}
export type MyChatList = { items: MyChat[]; channel_bot_url?: string; group_bot_url?: string }
export type MyChatUpdate = { approval?: Approval; windows?: Window[]; daily_cap?: number }
export type ChatEarning = { chat_id: number; title: string; earned: Money; pending: Money; joins: number }
export type MyEarnings = { total: Money; pending: Money; chats: ChatEarning[] }

const q = (o: Record<string, string | number | undefined>) => {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(o)) if (v !== undefined && v !== '') p.set(k, String(v))
  const s = p.toString()
  return s ? '?' + s : ''
}

export const adminPublishers = {
  list: (o: { kind?: string; state?: string; q?: string; cursor?: string; limit?: number }) => call<PubChatList>('GET', '/api/admin/ads/publishers' + q(o)),
  chat: (id: number) => call<PubChatDetail>('GET', `/api/admin/ads/publishers/${id}`),
  review: (id: number, approve: boolean, rate?: Money, note = '') => call<PubChat>('POST', `/api/admin/ads/publishers/${id}/review`, { approve, rate, note }),
  update: (id: number, u: PubUpdate) => call<PubChat>('POST', `/api/admin/ads/publishers/${id}/update`, u),
  tiers: () => call<GroupTierTable>('GET', '/api/admin/ads/publisher-tiers'),
  saveTiers: (t: GroupTierTable) => call<GroupTierTable>('POST', '/api/admin/ads/publisher-tiers', t),
  ban: (target: BanTarget, id: number, reason: string, voidIt: boolean) => call<Ban>('POST', '/api/admin/ads/ban', { target, id, reason, void: voidIt }),
  unban: (target: BanTarget, id: number) => call<Ban>('POST', '/api/admin/ads/unban', { target, id }),
  bans: (o: { target?: BanTarget; active?: boolean; cursor?: string; limit?: number }) => call<{ items: Ban[]; next?: string }>('GET', '/api/admin/ads/bans' + q({ target: o.target, active: o.active ? 1 : undefined, cursor: o.cursor, limit: o.limit })),
  verifySource: (source: string, days = 30, recent = 30) => call<SourceVerification>('GET', '/api/admin/ads/verify/source' + q({ source, days, recent })),
  verifyUser: (user: number, recent = 30) => call<UserVerification>('GET', '/api/admin/ads/verify/user' + q({ user, recent })),
  audit: (o: AuditQuery) => call<AuditPage>('GET', '/api/admin/ads/audit' + q({ by: o.by, id: o.id, kinds: o.kinds?.join(','), from: o.from, to: o.to, cursor: o.cursor, limit: o.limit })),
}

export const myPublisher = {
  chats: () => call<MyChatList>('GET', '/api/ads/publisher/chats'),
  update: (id: number, u: MyChatUpdate) => call<MyChat>('POST', `/api/ads/publisher/chats/${id}`, u),
  earnings: () => call<MyEarnings>('GET', '/api/ads/publisher/earnings'),
}
