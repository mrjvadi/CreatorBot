import { useState } from 'react'
import { useT } from '../i18n'
import { describe } from '../lib'
import { useToast } from '../ui'
import type { LockSaved } from './api'

const PUBLIC_NOTICE = 'The bot may not invite here, so the public address is used.'

/** Runs one save at a time, keeps its refusal and tells about a public address. */
export function useSave(onDone: () => void) {
  const { t } = useT()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function save(op: () => Promise<LockSaved | void>) {
    setBusy(true)
    setError('')
    try {
      if ((await op())?.public) toast('ok', t(PUBLIC_NOTICE))
      onDone()
    } catch (e) {
      setError(describe(e))
      setBusy(false)
    }
  }
  return { busy, error, save }
}
