import { useState } from 'react'
import { Field, TextInput } from '../../../ui'
import { wholeNumber } from './rules'

// NumberField keeps what was typed; the value is NaN until it is a number.
export function NumberField({ label, hint, error, value, onChange }: { label: string; hint: string; error: string | null; value: number; onChange: (v: number) => void }) {
  const [text, setText] = useState('')
  const shown = Object.is(wholeNumber(text), value) ? text : Number.isNaN(value) ? text : String(value)
  return (
    <Field label={label} hint={hint} error={error}>
      <TextInput ltr inputMode="numeric" value={shown} onChange={(e) => { setText(e.target.value); onChange(wholeNumber(e.target.value)) }} />
    </Field>
  )
}
