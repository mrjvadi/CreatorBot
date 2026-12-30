// Newest-first lists with «load more»: one or several queries read side by
// side, each with its own keyset cursor.
import { useCallback, useEffect, useRef, useState } from 'react'
import { describe } from '../lib'

export const PAGE = 50

export type Source<T> = (before?: number) => Promise<T[]>

type State<T> = { state: 'loading' | 'ok' | 'error'; error: string; rows: T[]; more: boolean }

export function usePaged<T extends { id: number }>(sources: Source<T>[], key: string) {
  const [view, setView] = useState<State<T>>({ state: 'loading', error: '', rows: [], more: false })
  const [busy, setBusy] = useState(false)
  const cursors = useRef<(number | undefined | null)[]>([])
  const run = useRef(0)

  const read = useCallback(
    async (fresh: boolean, before: T[]) => {
      const turn = ++run.current
      if (fresh) cursors.current = sources.map(() => undefined)
      try {
        // null: that query has nothing older.
        const pages = await Promise.all(sources.map((get, i) => (cursors.current[i] === null ? Promise.resolve([]) : get(cursors.current[i] ?? undefined))))
        if (turn !== run.current) return
        pages.forEach((page, i) => (cursors.current[i] = page.length < PAGE ? null : page[page.length - 1]!.id))
        setView({ state: 'ok', error: '', rows: before.concat(...pages), more: cursors.current.some((c) => c !== null) })
      } catch (e) {
        if (turn === run.current) setView((v) => ({ ...v, state: 'error', error: describe(e) }))
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [key],
  )

  const reload = useCallback(() => {
    setView({ state: 'loading', error: '', rows: [], more: false })
    void read(true, [])
  }, [read])
  useEffect(reload, [reload])

  const loadMore = () => {
    setBusy(true)
    void read(false, view.rows).finally(() => setBusy(false))
  }
  const replace = (row: T) => setView((v) => ({ ...v, rows: v.rows.map((r) => (r.id === row.id ? row : r)) }))
  return { ...view, busy, reload, loadMore, replace }
}
