// The settings of one method: name, note, keys, limits and, for card to card,
// the deadline, the SMS setup and automatic approval.
import { useState, type FormEvent } from 'react'
import { Loader2 } from 'lucide-react'
import { digits } from '../discount/money'
import { useT } from '../i18n'
import { Link } from '../lib'
import { Notice, useToast } from '../ui'
import type { Kind, Method, PayApi, Switches } from './api'
import { DriverFields } from './DriverFields'
import { payError } from './errors'
import { bodyOf, check, draftOf, type Draft, type Errors } from './form'
import { LimitFields } from './LimitFields'
import { SmsSetup } from './SmsSetup'

const SMS_FIELDS = ['sms', 'forapp_key', 'rikhtam_key']

type Props = { api: PayApi; kind: Kind; method: Method | undefined; switches: Switches; currency: string; canManage: boolean; featuresPath: string; saved: () => Promise<void> }

export function MethodForm({ api, kind, method, switches, currency, canManage, featuresPath, saved }: Props) {
  const { t } = useT()
  const toast = useToast()
  const [draft, setDraft] = useState<Draft>(() => draftOf(kind, method, currency))
  const [errors, setErrors] = useState<Errors>({})
  const [failure, setFailure] = useState('')
  const [busy, setBusy] = useState(false)
  const card = kind.kind === 'card'
  const change = (next: Draft) => {
    setDraft(next)
    setErrors({})
  }
  async function submit(e: FormEvent) {
    e.preventDefault()
    const enabled = method?.enabled ?? false
    const found = check(kind, method, draft, currency, enabled)
    setErrors(found)
    setFailure('')
    if (Object.keys(found).length) return
    setBusy(true)
    try {
      const m = await api.saveMethod(kind.kind, bodyOf(method, draft, currency, enabled))
      setDraft(draftOf(kind, m, currency))
      toast('ok', t('Saved'))
      await saved()
    } catch (err) {
      setFailure(payError(err, t, 'settings'))
    } finally {
      setBusy(false)
    }
  }
  const fields = { method, draft, errors, change }
  const own = kind.fields.filter((f) => !card || !SMS_FIELDS.includes(f.name))
  return (
    <form className="card" onSubmit={(e) => void submit(e)} noValidate>
      <h2>{t('Settings')}</h2>
      <fieldset className="pay-fields" disabled={!canManage || busy}>
        {!card && <DriverFields {...fields} fields={own} />}
        <LimitFields draft={draft} errors={errors} change={change} currency={currency} />
        {card && <DriverFields {...fields} fields={own} />}
        {card && <SmsSetup {...fields} fields={kind.fields.filter((f) => SMS_FIELDS.includes(f.name))} switchOn={switches.pay_sms} featuresPath={featuresPath} />}
        {card && (
          <fieldset className="pay-group">
            <legend>{t('Automatic approval')}</legend>
            {!switches.pay_auto_approve && (
              <Notice kind="warn">
                {t('Automatic approval is switched off for the whole bot.')} <Link to={featuresPath}>{t('Features')}</Link>
              </Notice>
            )}
            <label className="field">
              <span className="field-label">{t('Approve a receipt by itself after (minutes)')}</span>
              <input dir="ltr" inputMode="numeric" value={draft.auto} aria-invalid={!!errors.auto} onChange={(e) => change({ ...draft, auto: digits(e.target.value) })} />
              <span className={errors.auto ? 'field-error' : 'hint'}>{errors.auto ? t(errors.auto.key, errors.auto.params) : t('Empty means never: you check every receipt.')}</span>
            </label>
            {Number(draft.auto) > 0 && <Notice kind="warn">{t('A receipt nobody looked at counts as paid after this time. A fake receipt would be accepted too.')}</Notice>}
          </fieldset>
        )}
      </fieldset>
      {Object.keys(errors).length > 0 && <Notice kind="error">{t('Some fields need your attention; they are marked above.')}</Notice>}
      {failure && <Notice kind="error">{failure}</Notice>}
      {canManage && (
        <div className="pay-save">
          <button type="submit" disabled={busy}>
            {busy && <Loader2 className="spin" aria-hidden />} {t('Save settings')}
          </button>
        </div>
      )}
    </form>
  )
}
