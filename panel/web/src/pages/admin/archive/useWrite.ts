import { useCallback, useRef, useState } from 'react'
import { useT } from '../../../i18n'
import { useErrorText } from '../../../ui'
import { writeError } from './model'

export type WriteError = { key: string; text: string }

/**
 * useWrite runs one write at a time per key: `busy` names the running key (its
 * button shows progress and is disabled), `error` is the sentence for the
 * control that failed, shown beside it. A double click cannot start a second
 * run of the same key.
 */
export function useWrite() {
  const { t } = useT()
  const errText = useErrorText()
  const [busy, setBusy] = useState<string | null>(null)
  const [error, setError] = useState<WriteError | null>(null)
  const running = useRef<string | null>(null)

  const run = useCallback(
    async (key: string, work: () => Promise<unknown>): Promise<boolean> => {
      if (running.current) return false
      running.current = key
      setBusy(key)
      setError(null)
      try {
        await work()
        return true
      } catch (e) {
        setError({ key, text: writeError(e, t, errText) })
        return false
      } finally {
        running.current = null
        setBusy(null)
      }
    },
    [t, errText],
  )
  const clear = useCallback(() => setError(null), [])
  return { busy, error, run, clear }
}

/** The error text for one key, if that key is the one that failed. */
export const errorOf = (e: WriteError | null, key: string): string | null => (e && e.key === key ? e.text : null)
