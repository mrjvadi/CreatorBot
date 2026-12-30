import { useState } from 'react'
import { useT } from '@kit/i18n'
import { describe } from '@kit/lib'
import { useToast } from '@kit/ui'

/** Runs one call at a time, says how it went, then rereads. */
export function useAct(reload: () => void) {
  const { t } = useT()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  async function act(call: () => Promise<unknown>, done: string): Promise<boolean> {
    setBusy(true)
    try {
      await call()
      toast('ok', t(done))
      return true
    } catch (e) {
      toast('error', t(describe(e)))
      return false
    } finally {
      setBusy(false)
      reload()
    }
  }
  return [act, busy] as const
}
