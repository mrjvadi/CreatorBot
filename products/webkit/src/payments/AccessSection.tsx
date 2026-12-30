// Who may use a method: with anybody allowed, only they see it; a blocked
// person never does.
import { useState, type FormEvent } from 'react'
import { Loader2, X } from 'lucide-react'
import { digits } from '../discount/money'
import { useT } from '../i18n'
import { useLoad, when } from '../lib'
import { Notice, Skeleton, useToast } from '../ui'
import type { Access, PayApi } from './api'
import { payError } from './errors'
import { FieldInput } from './FieldInput'

export function AccessSection({ api, kind, canManage }: { api: PayApi; kind: string; canManage: boolean }) {
  const { t } = useT()
  const toast = useToast()
  const [list, reload] = useLoad(() => api.access(kind), [kind])
  const set = (user: number, mode: Access['mode'] | '', note = '') =>
    api.setAccess(kind, user, mode, note).then(
      () => {
        reload()
        return true
      },
      (e) => {
        toast('error', payError(e, t, 'settings'))
        return false
      },
    )
  const people = list.state === 'ok' ? list.data : []
  const allowing = people.some((p) => p.mode === 'allow')
  return (
    <section className="card">
      <h2>{t('Who can use it')}</h2>
      <p className="lead">{allowing ? t('Only the allowed people see this method, and never the blocked ones.') : t('Everybody sees this method except blocked people.')}</p>
      {canManage && <AddForm onAdd={set} />}
      {list.state === 'loading' && <Skeleton rows={2} />}
      {list.state === 'error' && (
        <Notice kind="error" retry={reload}>
          {t(list.error)}
        </Notice>
      )}
      {list.state === 'ok' && people.length === 0 && <p className="muted small">{t('Nobody is on the list.')}</p>}
      {people.length > 0 && (
        <ul className="items">
          {people.map((p) => (
            <li key={p.user_id}>
              <span className={'pill ' + (p.mode === 'allow' ? 'ok' : 'off')}>{p.mode === 'allow' ? t('Allowed') : t('On the block list')}</span>
              <span className="grow">
                <span className="ltr num">{p.user_id}</span>
                <span className="muted small pay-note">
                  {p.note ? p.note + ' · ' : ''}
                  {when(p.at)}
                </span>
              </span>
              {canManage && (
                <button type="button" className="ghost icon" aria-label={t('Take {user} off the list', { user: p.user_id })} onClick={() => void set(p.user_id, '')}>
                  <X />
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

function AddForm({ onAdd }: { onAdd: (user: number, mode: Access['mode'], note: string) => Promise<boolean> }) {
  const { t } = useT()
  const [user, setUser] = useState('')
  const [mode, setMode] = useState<Access['mode']>('block')
  const [note, setNote] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!Number(user)) {
      setError(t('Type the person’s numeric Telegram ID.'))
      return
    }
    setBusy(true)
    const added = await onAdd(Number(user), mode, note.trim())
    setBusy(false)
    if (!added) return
    setUser('')
    setNote('')
  }
  return (
    <form className="pay-access" onSubmit={(e) => void submit(e)} noValidate>
      <FieldInput label={t('Telegram ID')} error={error}>
        {(a11y) => (
          <input
            {...a11y}
            dir="ltr"
            inputMode="numeric"
            value={user}
            onChange={(e) => {
              setUser(digits(e.target.value).slice(0, 15))
              setError('')
            }}
          />
        )}
      </FieldInput>
      <FieldInput label={t('What')}>
        {(a11y) => (
          <select {...a11y} value={mode} onChange={(e) => setMode(e.target.value === 'allow' ? 'allow' : 'block')}>
            <option value="block">{t('Block them')}</option>
            <option value="allow">{t('Allow')}</option>
          </select>
        )}
      </FieldInput>
      <FieldInput label={t('Note (only you see it)')}>{(a11y) => <input {...a11y} maxLength={300} value={note} onChange={(e) => setNote(e.target.value)} />}</FieldInput>
      <button type="submit" className="secondary" disabled={busy}>
        {busy && <Loader2 className="spin" aria-hidden />} {t('Add to the list')}
      </button>
    </form>
  )
}
