// One idempotency key per money attempt. The key of "what the person is after"
// is kept until the server has judged it, so a lost answer and a second press
// reach the same order. Kept in sessionStorage so a reload does not forget it;
// a key is no secret.

import { judged } from './client'

export type AttemptStore = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>

function uuid(): string {
  if (crypto.randomUUID) return crypto.randomUUID()
  const b = crypto.getRandomValues(new Uint8Array(16))
  b[6] = (b[6]! & 0x0f) | 0x40
  b[8] = (b[8]! & 0x3f) | 0x80
  const h = [...b].map((x) => x.toString(16).padStart(2, '0')).join('')
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`
}

function session(): AttemptStore | null {
  try {
    window.sessionStorage.getItem('x')
    return window.sessionStorage
  } catch {
    return null
  }
}

const memory = new Map<string, string>()

export function createAttempts(prefix: string, store: AttemptStore | null = session()) {
  const name = (mark: string) => `${prefix}:${mark}`
  const read = (mark: string) => memory.get(name(mark)) ?? store?.getItem(name(mark)) ?? null
  const forget = (mark: string) => {
    memory.delete(name(mark))
    store?.removeItem(name(mark))
  }
  return {
    /** Runs `send` under the key of this attempt. */
    async run<T>(mark: string, send: (key: string) => Promise<T>): Promise<T> {
      const key = read(mark) ?? uuid()
      memory.set(name(mark), key)
      store?.setItem(name(mark), key)
      try {
        const out = await send(key)
        forget(mark)
        return out
      } catch (e) {
        if (judged(e)) forget(mark)
        throw e
      }
    },
  }
}
