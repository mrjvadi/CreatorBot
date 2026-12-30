import { useState } from 'react'
import { ApiError } from '../api'
import { describe } from '../lib/load'

/** Runs an async action with a busy flag and an error line. */
export function useAction(): [<T>(f: () => Promise<T>) => Promise<T | undefined>, boolean, string, (e: string) => void] {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function run<T>(f: () => Promise<T>): Promise<T | undefined> {
    setBusy(true)
    setError('')
    try {
      return await f()
    } catch (e) {
      setError(describe(e))
      return undefined
    } finally {
      setBusy(false)
    }
  }
  return [run, busy, error, setError]
}

/** The state of a form's submit: busy, the error text and the field the server named. */
export function useSubmit() {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [field, setField] = useState('')
  return {
    busy,
    error,
    /** aria-invalid for the field the server refused. */
    bad: (k: string) => (field === k ? { 'aria-invalid': true as const } : {}),
    clear: () => {
      setError('')
      setField('')
    },
    async run(f: () => Promise<void>) {
      setBusy(true)
      setError('')
      setField('')
      try {
        await f()
      } catch (e) {
        setError(describe(e))
        if (e instanceof ApiError) setField(e.field)
      } finally {
        setBusy(false)
      }
    },
  }
}
