import { useEffect, useState } from 'react'
import { Loader2, Save } from 'lucide-react'
import { useT } from '../i18n'
import { describe } from '../lib'
import { Field, Notice, useToast } from '../ui'
import { MAX_AD_BUTTONS, type PromoState } from './api'
import { clampMax } from './max'

/** «حداکثر دکمهٔ تبلیغ»: how many ad buttons one bot may show at once. */
export function MaxField({ value, canManage, save }: { value: number; canManage: boolean; save: (max: number) => Promise<PromoState> }) {
  const { t } = useT()
  const toast = useToast()
  const [draft, setDraft] = useState(String(value))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  useEffect(() => setDraft(String(value)), [value])

  async function submit() {
    setBusy(true)
    setError('')
    try {
      await save(clampMax(draft))
      toast('ok', t('Saved'))
    } catch (e) {
      setError(describe(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="stack">
      <Field label={t('Most ad buttons at once')} hint={t('From 0 to {n}. Zero turns ads off in this bot.', { n: String(MAX_AD_BUTTONS) })}>
        <div className="row">
          <input type="number" min={0} max={MAX_AD_BUTTONS} inputMode="numeric" value={draft} disabled={!canManage || busy} onChange={(e) => setDraft(e.target.value)} />
          {canManage && (
            <button type="button" disabled={busy || clampMax(draft) === value} onClick={() => void submit()}>
              {busy ? <Loader2 className="spin" /> : <Save />} {t('Save')}
            </button>
          )}
        </div>
      </Field>
      {error && <Notice kind="error">{t(error)}</Notice>}
    </div>
  )
}
