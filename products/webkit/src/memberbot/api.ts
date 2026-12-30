// The two calls every panel makes about the paired ممبر bot. Shapes mirror
// kit/link (GET /api/links, DELETE /api/links/{address}) and kit/memberlink
// (GET /api/member/channels).

import type { Call } from '../api'

/** One paired bot, as kit/link lists it. Only `product === 'member'` matters here. */
export type MemberLink = {
  address: string
  product: string
  username: string
  label: string
  connected: boolean
  connected_at?: string
  last_seen_at?: string
  /** A short machine word; empty when the last exchange worked. */
  last_error?: string
}

/** A chat the ممبر can check. */
export type MemberChannel = {
  chat_id: number
  title: string
  username: string
  url: string
  accepts_requests: boolean
  /** False while the ممبر has lost the rights it needs there. */
  ok: boolean
  /** The ممبر's @username without the @. */
  member: string
}

export type MemberChannels = {
  /** False when the bot runs without the bus: no ممبر can be asked. */
  enabled: boolean
  channels: MemberChannel[]
  /** ممبرها that could not be asked right now. */
  unreachable: string[]
}

export function memberbotApi(call: Call) {
  return {
    links: () => call<{ items: MemberLink[] }>('GET', 'api/links').then((r) => r.items.filter((l) => l.product === 'member')),
    unlink: (address: string) => call<{ ok: boolean }>('DELETE', `api/links/${encodeURIComponent(address)}`),
    channels: () => call<MemberChannels>('GET', 'api/member/channels'),
  }
}
