// A settings form loaded from one call and saved with one call: the draft, the
// dirty flag and the server's refusal next to its field.
import { useEffect, useState } from 'react'
import { useT } from '../i18n'
import { useLoad } from '../lib/load'
import { useToast } from '../ui'
import { useSubmit } from '../discount/hooks'

export function useForm<T extends object>(load: () => Promise<T>, save: (v: T) => Promise<T>) {
  const { t } = useT()
  const toast = useToast()
  const [data, reload, set] = useLoad(load, [])
  const [draft, setDraft] = useState<T | null>(null)
  const submit = useSubmit()
  const stored = data.state === 'ok' ? data.data : null
  useEffect(() => setDraft(stored), [stored])
  const dirty = !!draft && !!stored && JSON.stringify(draft) !== JSON.stringify(stored)
  return {
    data,
    reload,
    draft,
    stored,
    dirty,
    submit,
    patch: (p: Partial<T>) => setDraft((d) => (d ? { ...d, ...p } : d)),
    reset: () => { submit.clear(); setDraft(stored) },
    save: () => submit.run(async () => { if (draft) { set(await save(draft)); toast('ok', t('Saved')) } }),
  }
}
