// A list that loads page by page with a keyset cursor; `reset` reloads from the top.
import { useCallback, useEffect, useRef, useState } from 'react'
import { describe } from '../lib/load'

export type Page<T> = { items: T[]; next: number | string | null }

export type Paged<T> = {
  items: T[]
  loading: boolean
  error: string
  more: boolean
  loadMore: () => void
  reload: () => void
  /** Replace one loaded row after an action. */
  patch: (f: (x: T) => T) => void
}

export function usePaged<T>(fetch: (cursor: number | string | null) => Promise<Page<T>>, deps: unknown[]): Paged<T> {
  const [items, setItems] = useState<T[]>([])
  const [next, setNext] = useState<number | string | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [tick, setTick] = useState(0)
  const seq = useRef(0)
  const fetchRef = useRef(fetch)
  fetchRef.current = fetch

  const run = useCallback((cursor: number | string | null, append: boolean) => {
    const mine = ++seq.current
    setLoading(true)
    setError('')
    fetchRef.current(cursor).then(
      (p) => {
        if (mine !== seq.current) return
        setItems((cur) => (append ? [...cur, ...p.items] : p.items))
        setNext(p.next)
        setLoading(false)
      },
      (e) => {
        if (mine !== seq.current) return
        setError(describe(e))
        setLoading(false)
      },
    )
  }, [])

  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => run(null, false), [run, tick, ...deps])
  return {
    items,
    loading,
    error,
    more: next !== null,
    loadMore: () => next !== null && run(next, true),
    reload: () => setTick((x) => x + 1),
    patch: (f) => setItems((cur) => cur.map(f)),
  }
}
