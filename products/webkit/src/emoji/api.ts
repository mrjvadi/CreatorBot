// The /api/emoji wire types (products/kit/emojilib) and the calls on them.

import type { Call } from '../api'

export type Kind = 'static' | 'animated' | 'video'
export type Emoji = { id: string; alt: string; set: string; kind: Kind; repaint?: boolean }
export type Yes = 'yes' | 'no' | 'unknown'
export type Places = { groups: Yes; channels: Yes }
export type Library = { on: boolean; items: Emoji[]; places: Places }
export type EmojiSet = { name: string; title: string; count: number; cover: string }
export type Found = { sets: EmojiSet[]; emoji: Emoji[] }

/** Where the chosen emoji will be sent; decides which limit is worth saying. */
export type Place = 'bot' | 'channel' | 'button'

export function createEmojiApi(call: Call) {
  return {
    library: () => call<Library>('GET', 'api/emoji'),
    search: (q: string) => call<Found>('GET', `api/emoji/search?q=${encodeURIComponent(q)}`),
    set: (name: string) => call<{ title: string; emoji: Emoji[] }>('GET', `api/emoji/set?name=${encodeURIComponent(name)}`),
    addSet: (link: string) => call<{ title: string; added: number }>('POST', 'api/emoji/sets', { link }),
    keep: (id: string) => call('POST', 'api/emoji/keep', { id }),
    remove: (id: string) => call('DELETE', `api/emoji/${id}`),
  }
}
export type EmojiApi = ReturnType<typeof createEmojiApi>

/** The picture's address; thumb is its still picture. */
export const fileUrl = (id: string, thumb = false) => `api/emoji/file/${id}${thumb ? '?thumb=1' : ''}`
