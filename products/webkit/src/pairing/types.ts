// The shapes of kit/link's pairing routes (GET /api/links …) and of the hub
// that lists the owner's bots.

export type PairRole = 'provider' | 'consumer'

/** One paired bot, as this bot's kit/link lists it. */
export type Pair = {
  address: string
  product: string
  username: string
  label: string
  role: PairRole
  key_id: number
  connected: boolean
  rotating: boolean
  connected_at?: string
  last_seen_at?: string
  /** A short machine word from the bus; empty when the last exchange worked. */
  last_error?: string
}

/** A new or rotated key. It passes through the browser from one request to the next and is never stored or shown. */
export type Issued = { link: Pair; key_id: number; key: string }

/** A bot's own address, product and @username (without the @). */
export type SelfInfo = { address: string; product: string; username: string }

/** One of the owner's bots in the hub. */
export type HubBot = { instance: string; product: string; title: string }

export type Step = 'identify' | 'create' | 'send' | 'confirm'
export const STEPS: Step[] = ['identify', 'create', 'send', 'confirm']
