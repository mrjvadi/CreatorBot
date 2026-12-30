// What every method has: the owner's name for it, a note and the limits.
import { digits, latin } from '../discount/money'
import { useT } from '../i18n'
import { FieldInput } from './FieldInput'
import type { Draft, Errors } from './form'
import { unitOf } from './money'

type Props = { draft: Draft; errors: Errors; change: (d: Draft) => void; currency: string }

export function LimitFields({ draft, errors, change, currency }: Props) {
  const { t } = useT()
  const unit = unitOf(currency, t)
  const error = (name: string) => {
    const e = errors[name]
    return e && t(e.key, e.params)
  }
  const amountField = (name: 'min' | 'max', label: string) => (
    <FieldInput label={label} hint={t('Empty means no limit.')} error={error(name)}>
      {(a11y) => <input {...a11y} dir="ltr" inputMode="decimal" value={draft[name]} onChange={(e) => change({ ...draft, [name]: latin(e.target.value).replace(/[^0-9.]/g, '') })} />}
    </FieldInput>
  )
  return (
    <>
      <FieldInput label={t('Name customers see')} hint={t('Empty keeps the usual name.')}>
        {(a11y) => <input {...a11y} maxLength={64} value={draft.label} onChange={(e) => change({ ...draft, label: e.target.value })} />}
      </FieldInput>
      <FieldInput label={t('Note for customers')}>
        {(a11y) => <textarea {...a11y} rows={3} maxLength={500} value={draft.note} onChange={(e) => change({ ...draft, note: e.target.value })} />}
      </FieldInput>
      <div className="pay-pair">
        {amountField('min', t('Smallest amount ({unit})', { unit }))}
        {amountField('max', t('Largest amount ({unit})', { unit }))}
      </div>
      <FieldInput label={t('Only for accounts older than (days)')} hint={t('Empty means everybody.')} error={error('age')}>
        {(a11y) => <input {...a11y} dir="ltr" inputMode="numeric" value={draft.age} onChange={(e) => change({ ...draft, age: digits(e.target.value) })} />}
      </FieldInput>
    </>
  )
}
