import { useCallback, useState } from 'react'
import { ApiError } from '../../../api'
import { describe } from '../../../lib'
import { lastName, type FieldErrors } from './rules'

// useAttempt runs one write and sorts out why it did not happen: someone else
// changed it (409), a field is wrong (422), or anything else.
export function useAttempt() {
  const [busy, setBusy] = useState(false)
  const [conflict, setConflict] = useState(false)
  const [fields, setFields] = useState<FieldErrors>({})
  const [failure, setFailure] = useState<string | null>(null)
  const clear = useCallback(() => {
    setConflict(false)
    setFields({})
    setFailure(null)
  }, [])
  const attempt = useCallback(async <T,>(write: () => Promise<T>, done: (v: T) => void, wrong: FieldErrors = {}) => {
    clear()
    if (Object.keys(wrong).length) {
      setFields(wrong)
      return false
    }
    setBusy(true)
    try {
      done(await write())
      return true
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) setConflict(true)
      else if (e instanceof ApiError && e.status === 422 && e.field) setFields({ [lastName(e.field)]: e.message })
      else setFailure(describe(e))
      return false
    } finally {
      setBusy(false)
    }
  }, [clear])
  return { busy, conflict, fields, failure, attempt, clear }
}
