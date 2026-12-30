import { useCallback, useEffect, useState } from 'react'
import { ApiError } from '../api'
import { faSafe } from './format'

export type Loaded<T> = { state: 'loading' } | { state: 'error'; error: string } | { state: 'ok'; data: T }

export function useLoad<T>(load: () => Promise<T>, deps: unknown[]): [Loaded<T>, () => void, (d: T) => void] {
  const [v, setV] = useState<Loaded<T>>({ state: 'loading' })
  const [tick, setTick] = useState(0)
  useEffect(() => {
    let live = true
    setV({ state: 'loading' })
    load().then(
      (data) => live && setV({ state: 'ok', data }),
      (e) => live && setV({ state: 'error', error: describe(e) }),
    )
    return () => {
      live = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick])
  const reload = useCallback(() => setTick((t) => t + 1), [])
  const set = useCallback((data: T) => setV({ state: 'ok', data }), [])
  return [v, reload, set]
}

// describe turns an error into a sentence; the result is a dictionary key
// (or a server message), so pass it through t().
export function describe(e: unknown): string {
  if (e instanceof ApiError) return faSafe(e.message, 'Something went wrong')
  if (e instanceof TypeError) return 'Could not reach the server'
  return e instanceof Error ? e.message : String(e)
}
