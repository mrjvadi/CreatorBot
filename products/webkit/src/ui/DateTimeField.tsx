import { CalendarClock, X } from 'lucide-react'
import { langMeta, useT } from '../i18n'
import { fromLocalInput, toLocalInput, when } from '../lib'
import { JalaliPicker } from './JalaliPicker'

// ── date and time ──────────────────────────────────────────────────────────
// Value is "YYYY-MM-DDTHH:mm" in local time, or "" for none: the same string a
// datetime-local input uses, so callers do not care how it is picked. In
// Persian the date is picked as a Jalali date (year / month / day) and the
// time as two plain numbers; in English the browser's own picker is used.
// Quick buttons and a spelled-out summary make the result unambiguous.

function inDays(days: number, hour = 23, minute = 59): string {
  const d = new Date()
  d.setDate(d.getDate() + days)
  return toLocalInput(new Date(d.getFullYear(), d.getMonth(), d.getDate(), hour, minute).toISOString())
}

export function DateTimeField({ value, onChange, label, hint, emptyText, summary = 'Ends' }: { value: string; onChange: (v: string) => void; label: string; hint?: string; emptyText: string; /** what the chosen moment is (dictionary key) */ summary?: string }) {
  const { t, lang } = useT()
  const set = value !== ''
  const iso = fromLocalInput(value)
  const quick = [
    { d: 1, label: t('Tomorrow') },
    { d: 7, label: t('In a week') },
    { d: 30, label: t('In a month') },
  ]
  return (
    <fieldset className="dtf">
      <legend className="field-label">{label}</legend>
      <div className="dtf-quick">
        {quick.map((q) => (
          <button key={q.d} type="button" className="secondary" onClick={() => onChange(inDays(q.d))}>
            {q.label}
          </button>
        ))}
        {set && (
          <button type="button" className="ghost" onClick={() => onChange('')}>
            <X /> {t('Clear')}
          </button>
        )}
      </div>
      {!set && (
        <p className="dtf-empty">
          <CalendarClock /> {emptyText}
        </p>
      )}
      {set && langMeta(lang).calendar === 'persian' && (
        <JalaliPicker value={value} onChange={onChange} words={{ year: t('Year'), month: t('Month'), day: t('Day'), hour: t('Hour'), minute: t('Minute') }} />
      )}
      {set && langMeta(lang).calendar !== 'persian' && (
        <input type="datetime-local" aria-label={label} value={value} onChange={(e) => onChange(e.target.value)} className="dtf-native" />
      )}
      {set && iso && (
        <p className="dtf-sum" aria-live="polite">
          <CalendarClock /> {t(summary)}: <strong>{when(iso)}</strong>
        </p>
      )}
      {hint && <span className="hint">{hint}</span>}
    </fieldset>
  )
}

