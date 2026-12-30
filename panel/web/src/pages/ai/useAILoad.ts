import { useCallback, useEffect, useState } from 'react'
import { ApiError } from '../../api'
import { AI_NOT_RUNNING, useAIError } from './shared'

export type AILoad<T> = { state: 'loading' } | { state: 'off' } | { state: 'error'; error: string } | { state: 'ok'; data: T }

// useAILoad loads from the AI service, telling "not running" apart from a
// failure. set replaces the data with what a save returned.
export function useAILoad<T>(load: () => Promise<T>, deps: unknown[]): [AILoad<T>, () => void, (d: T) => void] {
  const [v, setV] = useState<AILoad<T>>({ state: 'loading' })
  const [tick, setTick] = useState(0)
  const errText = useAIError()
  useEffect(() => {
    let live = true
    setV({ state: 'loading' })
    load().then(
      (data) => live && setV({ state: 'ok', data }),
      (e) => live && setV(e instanceof ApiError && e.reason === AI_NOT_RUNNING ? { state: 'off' } : { state: 'error', error: errText(e) }),
    )
    return () => {
      live = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick])
  return [v, useCallback(() => setTick((x) => x + 1), []), useCallback((data: T) => setV({ state: 'ok', data }), [])]
}
