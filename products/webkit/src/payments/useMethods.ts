// The overview of methods and the writes that happen from the list.
import { useState } from 'react'
import { useT } from '../i18n'
import { useLoad } from '../lib'
import { useToast } from '../ui'
import type { Method, Overview, PayApi } from './api'
import { payError } from './errors'
import { toggled } from './form'

export function useOverview(api: PayApi) {
  // A reload after a save keeps what is on screen, so the form is not lost.
  const [first, retry] = useLoad(() => api.overview(), [])
  const [fresh, setFresh] = useState<Overview | null>(null)
  const list = fresh ? ({ state: 'ok', data: fresh } as const) : first
  const refresh = () => api.overview().then(setFresh)
  return { list, retry, refresh, set: setFresh }
}

export function useMethodActions(api: PayApi, refresh: () => Promise<void>) {
  const { t } = useT()
  const toast = useToast()
  const [busy, setBusy] = useState('')
  const run = (key: string, work: () => Promise<unknown>) => {
    setBusy(key)
    return work()
      .catch((e) => toast('error', payError(e, t, 'settings')))
      .then(() => refresh().catch(() => undefined))
      .finally(() => setBusy(''))
  }
  return {
    busy,
    toggle: (kind: string, m: Method | undefined, on: boolean) => run(kind, () => api.saveMethod(kind, toggled(m, on))),
    reorder: (kinds: string[]) => run('order', () => api.order(kinds)),
  }
}
