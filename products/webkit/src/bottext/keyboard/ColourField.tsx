// Telegram's colours of a button.

import { useT } from '../../i18n'

const COLOURS = [
  { value: '', label: 'No colour' },
  { value: 'primary', label: 'Blue' },
  { value: 'success', label: 'Green' },
  { value: 'danger', label: 'Red' },
]

/** `danger` offers red even when the value is not red already. */
export function ColourField({ value, danger, onChange }: { value: string; danger: boolean; onChange: (c: string) => void }) {
  const { t } = useT()
  return (
    <div className="kb-colour">
      <span className="field-label">{t('Colour')}</span>
      <div className="seg" role="group" aria-label={t('Colour')}>
        {COLOURS.filter((c) => c.value !== 'danger' || danger || value === 'danger').map((c) => (
          <button key={c.value} type="button" aria-pressed={value === c.value} onClick={() => onChange(c.value)}>
            <span className={'kb-dot ' + c.value} aria-hidden /> {t(c.label)}
          </button>
        ))}
      </div>
    </div>
  )
}
