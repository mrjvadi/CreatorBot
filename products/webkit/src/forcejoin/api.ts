// The lock routes of kit/forcejoin.

import type { Call } from '../api'
import type { Source } from '../features'

export type Lock = { id: number; chat_id: number; title: string; url: string; source: Source; active: boolean }
/** `public` is set when the bot could not invite and the public address was stored. */
export type LockSaved = { lock: Lock; public: boolean }
export type LockPatch = { title?: string; url?: string; source?: Source; renew?: boolean; active?: boolean }
export type LockCheck = { ok: boolean; result: string; has_link: boolean }
export type NewLock = { ref: string; title?: string; source: Source; url?: string }

export function createLocksApi(call: Call) {
  return {
    locks: () => call<{ items: Lock[] | null; off?: boolean }>('GET', 'api/locks').then((r) => ({ items: r.items ?? [], off: !!r.off })),
    addLock: (body: NewLock) => call<LockSaved>('POST', 'api/locks', body),
    patchLock: (id: number, body: LockPatch) => call<LockSaved>('PATCH', `api/locks/${id}`, body),
    deleteLock: (id: number) => call<{ ok: boolean }>('DELETE', `api/locks/${id}`),
    checkLock: (id: number) => call<LockCheck>('POST', `api/locks/${id}/check`),
  }
}

export type LocksApi = ReturnType<typeof createLocksApi>

/** The sentences for the codes a lock route refuses with, besides the link ones. */
export const LOCK_ERRORS: Record<string, string> = {
  not_admin: 'Neither the bot nor your member bot is an admin of this channel yet',
  no_chat: 'This channel was not found',
  not_a_chat: 'This is not a channel or a group',
}
