// The fields a method's kind asks for, as the API describes them. A stored
// secret is never shown: only that it is set.
import { useT } from '../i18n'
import { Switch } from '../ui'
import { digits } from '../discount/money'
import type { Field, Method } from './api'
import { FieldInput } from './FieldInput'
import { worded, type Draft, type Errors } from './form'

export type FieldsProps = {
  fields: Field[]
  method: Method | undefined
  draft: Draft
  errors: Errors
  change: (next: Draft) => void
}

export function DriverFields({ fields, method, draft, errors, change }: FieldsProps) {
  const { t } = useT()
  const set = (name: string, v: string) => change({ ...draft, values: { ...draft.values, [name]: v }, clear: draft.clear.filter((c) => c !== name) })
  return (
    <>
      {fields.map((f) => {
        const label = worded(f.label, f.name)
        const help = worded(f.help, '')
        const value = draft.values[f.name] ?? ''
        if (f.kind === 'switch')
          return <Switch key={f.name} label={label} hint={help || undefined} checked={value === '1' || value === 'true'} onChange={(on) => set(f.name, on ? '1' : '0')} />
        const stored = f.secret && (method?.secrets_set.includes(f.name) ?? false)
        const cleared = draft.clear.includes(f.name)
        const err = errors[f.name]
        return (
          <FieldInput key={f.name} label={label} required={f.required} hint={help || undefined} error={err && t(err.key, err.params)}>
            {(a11y) => (
              <>
                <input
                  {...a11y}
                  dir="ltr"
                  type="text"
                  inputMode={f.kind === 'number' ? 'numeric' : undefined}
                  autoComplete="off"
                  spellCheck={false}
                  maxLength={f.kind === 'text' && f.max ? f.max : undefined}
                  value={value}
                  placeholder={stored && !cleared ? '••••••••' : ''}
                  onChange={(e) => set(f.name, f.kind === 'number' ? digits(e.target.value) : e.target.value)}
                />
                {f.secret && (
                  <span className="pay-secret">
                    <span className={'pill ' + (stored && !cleared && !value ? 'ok' : 'warn')}>
                      {cleared ? t('Will be removed when you save') : value ? t('New, not saved yet') : stored ? t('Set') : t('Not set')}
                    </span>
                    {stored && !cleared && !value && <span className="hint">{t('Leave empty to keep it.')}</span>}
                    {stored && !cleared && !value && (
                      <button type="button" className="ghost sm" onClick={() => change({ ...draft, clear: [...draft.clear, f.name] })}>
                        {t('Delete it')}
                      </button>
                    )}
                  </span>
                )}
              </>
            )}
          </FieldInput>
        )
      })}
    </>
  )
}
