import { useState, type FormEvent } from 'react'
import { aiApi, type AISettings, type AISettingsView } from '../../../aiApi'
import { useT } from '../../../i18n'
import { Button, Card, CardHeader, Field, Notice, Switch, TextInput, useToast } from '../../../ui'
import { useAIError } from '../../ai/shared'
import { RateStatus } from './RateStatus'
import { readForm, toForm, type SettingsErrors, type SettingsForm } from './settingsForm'

const FIELDS: { key: Exclude<keyof SettingsForm, 'enabled'>; label: string; hint: string }[] = [
  { key: 'markup', label: 'Profit on top of cost (percent)', hint: '0 sells at cost.' },
  { key: 'rate', label: 'TON rate (dollars per TON)', hint: 'Turns the upstream’s dollar cost into TON.' },
  { key: 'minutes', label: 'Rate lifetime (minutes)', hint: 'After this the rate is no longer used.' },
  { key: 'ceiling', label: 'Daily platform ceiling (dollars)', hint: 'Upstream spend of all customers in one day; 0 refuses every call.' },
  { key: 'rpm', label: 'Requests per minute, per bot', hint: 'From 1 to 6000.' },
]

export function SettingsCard({ view, onSaved }: { view: AISettingsView; onSaved: (v: AISettingsView) => void }) {
  const { t } = useT()
  const toast = useToast()
  const errText = useAIError()
  const [form, setForm] = useState(() => toForm(view.settings))
  const [errors, setErrors] = useState<SettingsErrors>({})
  const [busy, setBusy] = useState<'save' | 'rate' | null>(null)
  const [error, setError] = useState('')

  async function send(settings: AISettings, newRate: boolean) {
    setBusy(newRate ? 'rate' : 'save')
    setError('')
    try {
      onSaved(await aiApi.saveSettings(settings, newRate))
      toast('ok', t(newRate ? 'The rate was confirmed' : 'Settings saved'))
    } catch (e) {
      setError(errText(e))
    } finally {
      setBusy(null)
    }
  }
  function submit(e: FormEvent) {
    e.preventDefault()
    const read = readForm(form)
    setErrors('errors' in read ? read.errors : {})
    if ('settings' in read) void send(read.settings, false)
  }

  return (
    <Card as="section">
      <CardHeader title={t('Selling AI')} />
      <RateStatus view={view} busy={busy === 'rate'} onConfirm={() => void send(view.settings, true)} />
      <form className="ai-form" onSubmit={submit} noValidate>
        <Switch label={t('AI service is on')} hint={t('Off stops AI for every bot.')} checked={form.enabled} onChange={(enabled) => setForm({ ...form, enabled })} />
        <div className="ai-grid">
          {FIELDS.map((f) => (
            <Field key={f.key} label={t(f.label)} hint={t(f.hint)} error={errors[f.key] ? t(errors[f.key]!) : null}>
              <TextInput ltr inputMode="decimal" value={form[f.key]} onChange={(e) => setForm({ ...form, [f.key]: e.target.value })} />
            </Field>
          ))}
        </div>
        {error && <Notice tone="error">{error}</Notice>}
        <div>
          <Button type="submit" loading={busy === 'save'}>{t('Save settings')}</Button>
        </div>
      </form>
    </Card>
  )
}
