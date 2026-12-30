// A new button of the owner's own: its name and what it does.

import { useState, type FormEvent } from 'react'
import { useT } from '../../i18n'
import { Field } from '../../ui/form'
import type { OwnKind, View } from '../api'
import { isWebAddress } from '../edit'
import { KINDS } from './OwnFields'

export type NewButton = { kind: OwnKind; label: string; url: string; screen: string; text: string }

export function AddButton({ view, reply, onAdd, onCancel }: { view: View; reply: boolean; onAdd: (b: NewButton) => void; onCancel: () => void }) {
  const { t } = useT()
  const [form, setForm] = useState<NewButton>({ kind: reply ? 'text' : 'link', label: '', url: '', screen: '', text: '' })
  const [tried, setTried] = useState(false)
  const set = (change: Partial<NewButton>) => setForm((f) => ({ ...f, ...change }))
  const errors = {
    label: !form.label.trim() || form.label.trim().startsWith('/') ? 'A button label is one line of 1 to 32 characters and does not start with /.' : '',
    url: form.kind === 'link' && !isWebAddress(form.url.trim()) && !/^tg:\/\/\S+$/.test(form.url.trim()) ? 'Enter a full https:// or tg:// address.' : '',
    screen: form.kind === 'screen' && !form.screen ? 'Choose what the button opens.' : '',
    text: form.kind === 'text' && !form.text.trim() ? 'This text would be empty.' : '',
  }
  const error = (k: keyof typeof errors) => (tried && errors[k] ? <p className="field-error" role="alert">{t(errors[k])}</p> : null)
  function submit(e: FormEvent) {
    e.preventDefault()
    setTried(true)
    if (Object.values(errors).every((x) => !x)) onAdd({ ...form, label: form.label.trim(), url: form.url.trim() })
  }

  return (
    <form className="kb-panel" noValidate onSubmit={submit} aria-label={t('New button')}>
      <header><h3>{t('New button')}</h3></header>
      <div className="seg" role="group" aria-label={t('What it does')}>
        {KINDS.filter((k) => (!reply || k.kind !== 'link') && (view.targets.length > 0 || k.kind !== 'screen')).map((k) => (
          <button key={k.kind} type="button" aria-pressed={form.kind === k.kind} onClick={() => set({ kind: k.kind })}>{t(k.label)}</button>
        ))}
      </div>
      <Field label={t('Name of the button')}>
        <input dir="auto" maxLength={32} value={form.label} autoFocus onChange={(e) => set({ label: e.target.value })} />
      </Field>
      {error('label')}
      {form.kind === 'link' && (
        <Field label={t('Address (https://…)')} hint={t('An https address or a tg:// one.')}>
          <input dir="ltr" inputMode="url" value={form.url} placeholder="https://t.me/…" onChange={(e) => set({ url: e.target.value })} />
        </Field>
      )}
      {error('url')}
      {form.kind === 'screen' && (
        <Field label={t('Screen it opens')}>
          <select value={form.screen} onChange={(e) => set({ screen: e.target.value })}>
            <option value="">{t('Choose…')}</option>
            {view.targets.map((x) => <option key={x.screen} value={x.screen}>{x.title}</option>)}
          </select>
        </Field>
      )}
      {error('screen')}
      {form.kind === 'text' && (
        <Field label={t('The message it sends')} hint={t('You can style it and add values after adding the button.')}>
          <textarea dir="auto" rows={3} value={form.text} onChange={(e) => set({ text: e.target.value })} />
        </Field>
      )}
      {error('text')}
      <div className="btn-row">
        <button type="submit" className="sm">{t('Add to the keyboard')}</button>
        <button type="button" className="ghost sm" onClick={onCancel}>{t('Cancel')}</button>
      </div>
    </form>
  )
}
