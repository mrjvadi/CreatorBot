import { JalaliPicker } from '@kit/ui/JalaliPicker'
import { useT } from '../i18n'
import { toLocalInput } from '../lib'
import { Button, Field, TextInput } from '../ui'
import './moment.css'

// A moment of a range or a limit: in Persian the shared Jalali picker, else the
// browser's own. "" is none. value and onChange use the datetime-local form.
export function Moment({ label, empty, value, onChange, suggest }: { label: string; empty: string; value: string; onChange: (v: string) => void; suggest: () => Date }) {
  const { t, lang } = useT()
  if (lang !== 'fa') {
    return (
      <Field label={label}>
        <TextInput ltr type="datetime-local" value={value} onChange={(e) => onChange(e.target.value)} />
      </Field>
    )
  }
  return (
    <fieldset className="moment">
      <legend>{label}</legend>
      {value ? (
        <>
          <JalaliPicker value={value} onChange={onChange} words={{ year: t('Year'), month: t('Month'), day: t('Day'), hour: t('Hour'), minute: t('Minute') }} />
          <Button size="sm" variant="secondary" onClick={() => onChange('')}>
            {t('Clear')}
          </Button>
        </>
      ) : (
        <p>
          <span>{empty}</span>
          <Button size="sm" variant="secondary" onClick={() => onChange(toLocalInput(suggest().toISOString()))}>
            {t('Choose a date')}
          </Button>
        </p>
      )}
    </fieldset>
  )
}
