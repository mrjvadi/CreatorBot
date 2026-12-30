import { useState } from 'react'
import { useT } from '../i18n'
import { Field } from '../ui'
import { digits, toMajor, toMinor, type MoneyConfig } from './money'

type Invalid = { 'aria-invalid'?: true }

/** A whole number held as a number, typed with either digit set. */
export function NumberField({ label, hint, value, onChange, invalid }: { label: string; hint?: string; value: number; onChange: (v: number) => void; invalid?: Invalid }) {
  return (
    <Field label={label} hint={hint}>
      <input className="ltr" inputMode="numeric" value={value === 0 ? '' : String(value)} placeholder="0" onChange={(e) => onChange(Number(digits(e.target.value).slice(0, 13)))} {...invalid} />
    </Field>
  )
}

/** An amount of money, held in minor units, with its reading in words underneath. */
export function MoneyField({ label, value, onChange, currency, money, invalid }: { label: string; value: number; onChange: (v: number) => void; currency: string; money: MoneyConfig; invalid?: Invalid }) {
  const { t } = useT()
  const places = money.decimals(currency)
  const [text, setText] = useState(() => toMajor(value, places))
  // what is typed stays («1.») unless the value changed from outside
  const shown = toMinor(text, places) === value ? text : toMajor(value, places)
  return (
    <Field label={label} hint={value > 0 ? money.format(value, currency, t) : undefined}>
      <input
        className="ltr"
        inputMode={places > 0 ? 'decimal' : 'numeric'}
        value={shown}
        placeholder="0"
        onChange={(e) => {
          const next = places > 0 ? e.target.value : digits(e.target.value).slice(0, 13)
          setText(next)
          onChange(toMinor(next, places))
        }}
        {...invalid}
      />
    </Field>
  )
}
