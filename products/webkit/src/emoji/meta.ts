// What an emoji is, asked by its id: texts and buttons hold only the id. The ids
// a page draws at once go in one request, and each is asked for once.

import type { Emoji } from './api'

export type Meta = Pick<Emoji, 'id' | 'alt' | 'kind' | 'repaint'>
type Waiter = { resolve: (m: Meta | null) => void; reject: (e: unknown) => void }

const BATCH = 200
const known = new Map<string, Promise<Meta | null>>()
let waiting = new Map<string, Waiter>()

/** null: the bot knows no such emoji. A failed request is asked again next time. */
export function emojiMeta(id: string): Promise<Meta | null> {
  let answer = known.get(id)
  if (!answer) {
    answer = new Promise<Meta | null>((resolve, reject) => {
      if (waiting.size === 0) setTimeout(flush, 16)
      waiting.set(id, { resolve, reject })
    })
    known.set(id, answer)
    answer.catch(() => known.delete(id))
  }
  return answer
}

function flush() {
  const all = [...waiting]
  waiting = new Map()
  for (let i = 0; i < all.length; i += BATCH) void ask(all.slice(i, i + BATCH))
}

async function ask(batch: [string, Waiter][]) {
  try {
    const ids = batch.map(([id]) => id).join(',')
    const res = await fetch(`api/emoji/kinds?ids=${encodeURIComponent(ids)}`, { credentials: 'same-origin' })
    if (!res.ok) throw new Error(`emoji kinds: ${res.status}`)
    const { items } = (await res.json()) as { items: Meta[] }
    const found = new Map(items.map((m) => [m.id, m]))
    for (const [id, w] of batch) w.resolve(found.get(id) ?? null)
  } catch (e) {
    for (const [, w] of batch) w.reject(e)
  }
}
