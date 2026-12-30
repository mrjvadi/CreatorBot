import { useCallback, useMemo, useState } from 'react'
import type { Call } from '../api'
import { useT } from '../i18n'
import { describe, useLoad } from '../lib/load'
import { createFeaturesApi } from './api'

/** The list and one write at a time per switch; a refusal is kept beside its row. */
export function useFeatures(call: Call) {
  const { lang } = useT()
  const api = useMemo(() => createFeaturesApi(call, lang), [call, lang])
  const [list, reload, setList] = useLoad(() => api.list(), [api])
  const [busy, setBusy] = useState<Record<string, boolean>>({})
  const [errors, setErrors] = useState<Record<string, string>>({})
  const change = useCallback(
    async (key: string, on: boolean) => {
      setBusy((b) => ({ ...b, [key]: true }))
      setErrors((e) => ({ ...e, [key]: '' }))
      try {
        setList(await api.set(key, on))
      } catch (e) {
        setErrors((x) => ({ ...x, [key]: describe(e) }))
      } finally {
        setBusy((b) => ({ ...b, [key]: false }))
      }
    },
    [api, setList],
  )
  return { list, reload, busy, errors, change }
}
