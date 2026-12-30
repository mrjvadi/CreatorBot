import { useState, type FormEvent } from 'react'
import { agentApi } from '../../../agentApi'
import { useT } from '../../../i18n'
import { describe } from '../../../lib'
import { Button, Card, CardHeader, Field, Notice, TextInput, useErrorText, useToast } from '../../../ui'
import { telegramID } from './rules'

export function AddPerson({ onAdded }: { onAdded: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const words = useErrorText()
  const [id, setID] = useState('')
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const value = telegramID(id)
  const add = async (e: FormEvent) => {
    e.preventDefault()
    if (value === null) return
    setBusy(true)
    setError('')
    try {
      await agentApi.setPerson(value, { allowed: true, ...(name.trim() ? { name: name.trim() } : {}) })
      toast('ok', t('Added to the list'))
      setID('')
      setName('')
      onAdded()
    } catch (x) {
      setError(describe(x))
    }
    setBusy(false)
  }
  return (
    <Card as="section">
      <CardHeader title={t('Add a person')} lead={t('Allows the person before their first message.')} />
      <form onSubmit={(e) => void add(e)} noValidate>
        <Field label={t('Telegram id')} error={id.trim() && value === null ? t('Enter a Telegram id: digits only.') : null}>
          <TextInput ltr inputMode="numeric" value={id} onChange={(e) => setID(e.target.value)} />
        </Field>
        <Field label={t('Name (optional)')}>
          <TextInput dir="auto" value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        {error && <Notice tone="error">{words(error)}</Notice>}
        <Button type="submit" loading={busy} disabled={value === null}>{t('Allow')}</Button>
      </form>
    </Card>
  )
}
