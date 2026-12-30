import { useState } from 'react'
import { Field, TextInput } from '../../../ui'
import { wordList } from './groupRules'

// A list typed with commas: the box keeps what is typed, the draft gets the words.
export function Words({ label, hint, error, value, onChange }: { label: string; hint: string; error: string | null; value: string[]; onChange: (v: string[]) => void }) {
  const [text, setText] = useState('')
  const shown = wordList(text).join('\n') === value.join('\n') ? text : value.join('، ')
  return (
    <Field label={label} hint={hint} error={error}>
      <TextInput dir="auto" value={shown} onChange={(e) => { setText(e.target.value); onChange(wordList(e.target.value)) }} />
    </Field>
  )
}
