// The calls the «تبلیغات» card makes. Shapes mirror kit/link (GET /api/links)
// and the bots' /api/promo routes.

import type { Call } from '../api'
import type { MemberLink } from '../memberbot/api'

/** The most ad buttons an owner may allow at once. */
export const MAX_AD_BUTTONS = 10

/** One ad button that is on now, as the bot would show it. */
export type ActiveAd = {
  id: number
  /** 0 when the ad is a plain link with no chat behind it. */
  chat_id: number
  title: string
  url: string
  /** `''`, `'primary'` or `'success'`. */
  style: string
  /** A mandatory ad is required like a lock. */
  mandatory: boolean
  priority: number
}

export type PromoState = {
  /** False when the bot runs without the bus: no ad bot can be asked. */
  enabled: boolean
  max: number
  active: ActiveAd[]
}

export function promoApi(call: Call) {
  return {
    links: () => call<{ items: MemberLink[] }>('GET', 'api/links').then((r) => r.items.filter((l) => l.product === 'promo')),
    unlink: (address: string) => call<{ ok: boolean }>('DELETE', `api/links/${encodeURIComponent(address)}`),
    state: () => call<PromoState>('GET', 'api/promo/active'),
    setMax: (max: number) => call<PromoState>('PUT', 'api/promo/max', { max }),
  }
}
