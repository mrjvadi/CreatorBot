import { useState, type FormEvent } from 'react'
import { useT } from '../i18n'
import { Field } from '../ui/form'
import type { EmojiApi } from './api'
import { emojiError } from './errors'

export function LinkTab({ api, on, onAdded }: { api: EmojiApi; on: boolean; onAdded: () => void }) {
  const { t } = useT()
  const [link, setLink] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    api.addSet(link.trim()).then(onAdded, (x) => setError(emojiError(x))).finally(() => setBusy(false))
  }
  if (!on) return <p className="hint">{t('The emoji library is switched off in the features.')}</p>
  return (
    <form onSubmit={submit}>
      <Field label={t('Link of an emoji set')} hint={t('In Telegram open the set, press share and paste its link here.')}>
        <input dir="ltr" inputMode="url" value={link} placeholder="https://t.me/addemoji/…" maxLength={200} onChange={(e) => setLink(e.target.value)} />
      </Field>
      {error && <p className="field-error" role="alert">{t(error)}</p>}
      <button type="submit" disabled={busy || !link.trim()}>{busy ? t('Adding…') : t('Add the set')}</button>
    </form>
  )
}
