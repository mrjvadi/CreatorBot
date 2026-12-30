// Loading with its three states, and a write that cannot be sent twice.

import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiError } from './client'

export type Resource<T> = { data: T | null; error: ApiError | null; loading: boolean; reload: () => void; set: (d: T) => void }

const asApi = (e: unknown) => (e instanceof ApiError ? e : new ApiError(0, 'network'))

/** `deps` are the values the request depends on; the old data stays while the new one loads for the same deps. */
export function useResource<T>(load: () => Promise<T>, deps: unknown[]): Resource<T> {
  const [state, setState] = useState<{ data: T | null; error: ApiError | null; loading: boolean }>({ data: null, error: null, loading: true })
  const [tick, setTick] = useState(0)
  const key = JSON.stringify(deps)
  const last = useRef(key)
  useEffect(() => {
    let live = true
    const same = last.current === key
    last.current = key
    setState((s) => ({ data: same ? s.data : null, error: null, loading: true }))
    load().then(
      (data) => live && setState({ data, error: null, loading: false }),
      (e: unknown) => live && setState((s) => ({ data: s.data, error: asApi(e), loading: false })),
    )
    return () => {
      live = false
    }
    // `load` is remade on every render; `deps` say when it means something new.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, tick])
  const reload = useCallback(() => setTick((n) => n + 1), [])
  const set = useCallback((data: T) => setState({ data, error: null, loading: false }), [])
  return { ...state, reload, set }
}

/** A write: `run` does nothing while one is under way. */
export function useAction<A extends unknown[]>(act: (...args: A) => Promise<void>) {
  const busy = useRef(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<ApiError | null>(null)
  const run = useCallback(
    async (...args: A) => {
      if (busy.current) return
      busy.current = true
      setPending(true)
      setError(null)
      try {
        await act(...args)
      } catch (e) {
        setError(asApi(e))
      } finally {
        busy.current = false
        setPending(false)
      }
    },
    [act],
  )
  return { run, pending, error, clear: useCallback(() => setError(null), []) }
}
