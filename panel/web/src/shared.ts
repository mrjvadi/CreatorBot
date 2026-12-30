// A tiny shared read cache: the dashboard, the alert centre and the command
// palette ask for the same lists (bots, wallet, purchases, stats). One request
// feeds all of them, a stale answer is shown while a fresh one loads, and only
// the shell polls (so opening a page never adds a polling timer of its own).

import { useCallback, useEffect, useState } from 'react'
import { describe, type Loaded } from './lib'

type Entry = { data?: unknown; error?: string; at: number; inflight?: Promise<void>; subs: Set<() => void> }
const store = new Map<string, Entry>()

function entry(key: string): Entry {
  let e = store.get(key)
  if (!e) {
    e = { at: 0, subs: new Set() }
    store.set(key, e)
  }
  return e
}

function fetchInto(key: string, load: () => Promise<unknown>): Promise<void> {
  const e = entry(key)
  if (e.inflight) return e.inflight
  e.inflight = load().then(
    (data) => {
      e.data = data
      e.error = undefined
      e.at = Date.now()
    },
    (err) => {
      e.error = describe(err)
      e.at = Date.now()
    },
  ).finally(() => {
    e.inflight = undefined
    e.subs.forEach((f) => f())
  })
  return e.inflight
}

/** useShared: cached answer for `key`. Revalidates on mount when older than `maxAge` (default 4 s) and every `poll` ms when asked. */
export function useShared<T>(key: string, load: () => Promise<T>, opts: { maxAge?: number; poll?: number; enabled?: boolean } = {}): [Loaded<T>, () => void] {
  const { maxAge = 4000, poll = 0, enabled = true } = opts
  const [, bump] = useState(0)
  const reload = useCallback(() => {
    void fetchInto(key, load)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key])
  useEffect(() => {
    if (!enabled) return
    const e = entry(key)
    const sub = () => bump((x) => x + 1)
    e.subs.add(sub)
    if (Date.now() - e.at > maxAge) void fetchInto(key, load)
    const id = poll ? window.setInterval(() => void fetchInto(key, load), poll) : 0
    return () => {
      e.subs.delete(sub)
      if (id) window.clearInterval(id)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, enabled, maxAge, poll])
  const e = entry(key)
  const state: Loaded<T> = !enabled ? { state: 'loading' } : e.data !== undefined ? { state: 'ok', data: e.data as T } : e.error ? { state: 'error', error: e.error } : { state: 'loading' }
  return [state, reload]
}

/** refreshShared forces a reload of a key that somebody is watching (e.g. after a money page opens). */
export function refreshShared(key: string, load: () => Promise<unknown>) {
  void fetchInto(key, load)
}
