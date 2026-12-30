import { useId, useState, type FormEvent } from 'react'
import { aiApi, type AIModel } from '../../../aiApi'
import { useT } from '../../../i18n'
import { Button, Dialog, Field, Notice, Switch, TextInput } from '../../../ui'
import { useAIError } from '../../ai/shared'
import { readModel, toModelForm, type ModelErrors, type ModelForm } from './modelForm'

type TextKey = Exclude<keyof ModelForm, 'enabled'>
const FIELDS: { key: TextKey; label: string; decimal?: boolean; upstream?: boolean; optional?: boolean }[] = [
  { key: 'alias', label: 'Name the bots use' },
  { key: 'upstream', label: 'Upstream', upstream: true },
  { key: 'model', label: 'Model at the upstream' },
  { key: 'input', label: 'Input price (dollars per million tokens)', decimal: true },
  { key: 'output', label: 'Output price (dollars per million tokens)', decimal: true },
  { key: 'max', label: 'Longest answer (tokens)', decimal: true },
  { key: 'fallbackUpstream', label: 'Fallback upstream', upstream: true, optional: true },
  { key: 'fallbackModel', label: 'Fallback model', optional: true },
]

// ModelDialog adds a model or edits one; the name is its identity, so it stays.
export function ModelDialog({ edit, models, onClose, onSaved }: { edit: AIModel | null; models: AIModel[]; onClose: () => void; onSaved: (list: AIModel[]) => void }) {
  const { t } = useT()
  const errText = useAIError()
  const formId = useId()
  const listId = useId()
  const [form, setForm] = useState(() => toModelForm(edit))
  const [errors, setErrors] = useState<ModelErrors>({})
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const upstreams = [...new Set(models.flatMap((m) => [m.upstream, m.fallback_upstream]).filter(Boolean))] as string[]

  async function submit(e: FormEvent) {
    e.preventDefault()
    const read = readModel(form, edit ? [] : models.map((m) => m.alias))
    setErrors('errors' in read ? read.errors : {})
    if (!('model' in read) || busy) return
    setBusy(true)
    setError('')
    try {
      onSaved((await aiApi.saveModel(read.model)).models)
    } catch (e) {
      setError(errText(e))
      setBusy(false)
    }
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={edit ? t('Edit model') : t('New model')}
      actions={
        <>
          <Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button>
          <Button type="submit" form={formId} loading={busy}>{t('Save')}</Button>
        </>
      }
    >
      <form id={formId} onSubmit={(e) => void submit(e)} noValidate>
        <div className="ai-grid">
          {FIELDS.map((f) => (
            <Field key={f.key} label={t(f.label)} optional={f.optional} error={errors[f.key] ? t(errors[f.key]!) : null}>
              <TextInput ltr inputMode={f.decimal ? 'decimal' : undefined} list={f.upstream ? listId : undefined} readOnly={f.key === 'alias' && !!edit}
                value={form[f.key]} onChange={(e) => setForm({ ...form, [f.key]: e.target.value })} />
            </Field>
          ))}
        </div>
        <datalist id={listId}>{upstreams.map((u) => <option key={u} value={u} />)}</datalist>
        <Switch label={t('Bots can use this model')} checked={form.enabled} onChange={(enabled) => setForm({ ...form, enabled })} />
      </form>
      {error && <Notice tone="error">{error}</Notice>}
    </Dialog>
  )
}
