import { useState, type FormEvent } from 'react'
import { accessApi } from '../../../accessApi'
import { useT } from '../../../i18n'
import { Button, Card, CardHeader, DateText, ErrorState, Field, Skeleton, Textarea, useErrorText } from '../../../ui'
import { useLive } from '../shared'
import '../../../styles/pages/access.css'

export function UserNotes({ id }: { id: string }) {
  const { t } = useT()
  const errorText = useErrorText()
  const list = useLive(() => accessApi.notes(id), [id])
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!note.trim() || busy) return
    setBusy(true)
    setError('')
    try {
      await accessApi.addNote(id, note.trim())
      setNote('')
      list.reload()
    } catch (err) {
      setError(errorText(err instanceof Error ? err.message : String(err)))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card>
      <CardHeader title={t('Internal note')} lead={t('Only panel admins see these. A note cannot be edited or deleted.')} />
      {list.loading ? (
        <Skeleton.List rows={2} />
      ) : !list.data ? (
        <ErrorState error={list.error} onRetry={list.reload} />
      ) : list.data.items.length === 0 ? (
        <p className="muted">{t('No note yet.')}</p>
      ) : (
        <ul className="acc-notes">
          {list.data.items.map((x) => (
            <li key={x.id}>
              <p>{x.note}</p>
              <span className="muted small">{t('by user {id}', { id: x.author.replace(/^user:/, '') })} · <DateText iso={x.at} style="datetime" /></span>
            </li>
          ))}
        </ul>
      )}
      <form className="stack" onSubmit={submit}>
        <Field label={t('Add note')}>
          <Textarea rows={2} maxLength={2000} value={note} onChange={(e) => setNote(e.target.value)} />
        </Field>
        {error && <p className="acc-error" role="alert">{error}</p>}
        <div><Button type="submit" size="sm" loading={busy} disabled={!note.trim()}>{t('Add note')}</Button></div>
      </form>
    </Card>
  )
}
