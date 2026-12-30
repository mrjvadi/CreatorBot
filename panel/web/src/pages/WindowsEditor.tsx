import { Plus, Trash2 } from 'lucide-react'
import type { Window } from '../publishersApi'
import { useT } from '../i18n'
import { n } from '../lib'
import { Button, IconButton, TextInput } from '../ui'

// When a chat may receive ads, in Tehran time. No window means all day.
// Days is a mask: bit i is time.Weekday(i), Sunday = 0; the week is shown
// from Saturday as people read it.

export const MAX_WINDOWS = 14
const WEEK: { bit: number; label: string }[] = [
  { bit: 6, label: 'Sat' },
  { bit: 0, label: 'Sun' },
  { bit: 1, label: 'Mon' },
  { bit: 2, label: 'Tue' },
  { bit: 3, label: 'Wed' },
  { bit: 4, label: 'Thu' },
  { bit: 5, label: 'Fri' },
]
const ALL = 127

const hhmm = (m: number) => `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`
const minutes = (v: string): number | null => {
  const m = /^(\d{1,2}):(\d{2})$/.exec(v)
  return m ? Math.min(1439, Number(m[1]) * 60 + Number(m[2])) : null
}

/** Whether every window has a day; the contract refuses an empty mask. */
export const windowsValid = (ws: Window[]): boolean => ws.length <= MAX_WINDOWS && ws.every((w) => w.days > 0 && w.days <= ALL)

export function WindowsEditor({ value, onChange }: { value: Window[]; onChange: (w: Window[]) => void }) {
  const { t } = useT()
  const set = (i: number, p: Partial<Window>) => onChange(value.map((w, j) => (j === i ? { ...w, ...p } : w)))
  return (
    <div className="pub-windows">
      {value.length === 0 && <p className="muted small">{t('All day, every day.')}</p>}
      {value.map((w, i) => (
        <div className="pub-window" key={i}>
          <div className="pub-days" role="group" aria-label={t('Days of window {n}', { n: n(i + 1) })}>
            {WEEK.map((d) => (
              <button key={d.bit} type="button" className="fchip" aria-pressed={(w.days & (1 << d.bit)) !== 0} onClick={() => set(i, { days: w.days ^ (1 << d.bit) })}>{t(d.label)}</button>
            ))}
          </div>
          <div className="pub-times">
            <label>
              <span className="muted small">{t('From')}</span>
              <TextInput type="time" value={hhmm(w.from)} onChange={(e) => set(i, { from: minutes(e.target.value) ?? w.from })} />
            </label>
            <label>
              <span className="muted small">{t('To')}</span>
              <TextInput type="time" value={hhmm(w.to)} onChange={(e) => set(i, { to: minutes(e.target.value) ?? w.to })} />
            </label>
            <IconButton icon={Trash2} variant="danger" label={t('Remove window {n}', { n: n(i + 1) })} onClick={() => onChange(value.filter((_, j) => j !== i))} />
          </div>
          {w.days === 0 && <p className="field-error" role="alert">{t('Pick at least one day.')}</p>}
        </div>
      ))}
      {value.length < MAX_WINDOWS && (
        <div>
          <Button variant="secondary" size="sm" icon={Plus} onClick={() => onChange([...value, { days: ALL, from: 9 * 60, to: 23 * 60 }])}>{t('Add a time window')}</Button>
        </div>
      )}
    </div>
  )
}
