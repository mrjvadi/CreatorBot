// Adding and changing a channel where the link is always the owner's own (see
// variant.ts).

import { useState } from 'react'
import { Loader2, Plus } from 'lucide-react'
import { useT } from '../i18n'
import { Field, Notice } from '../ui'
import type { Lock, LocksApi } from './api'
import { useSave } from './useSave'
import type { LocksVariant } from './variant'

type Props = { api: LocksApi; variant: LocksVariant; lock?: Lock; onClose: () => void; onDone: () => void }

export function PlainDialog({ api, variant, lock, onClose, onDone }: Props) {
  const { t } = useT()
  const { busy, error, save } = useSave(onDone)
  const [ref, setRef] = useState('')
  const [title, setTitle] = useState(lock?.title ?? '')
  const [url, setUrl] = useState(lock?.url ?? '')
  const incomplete = (!lock && !ref.trim()) || !title.trim() || !url.trim()
  const body = { title: title.trim(), source: 'own' as const, url: url.trim() }
  const send = () => save(() => (lock ? api.patchLock(lock.id, body) : api.addLock({ ref: ref.trim(), ...body })))
  return (
    <dialog ref={(d) => { if (d && !d.open) d.showModal() }} onClose={onClose}>
      <h2>{t(lock ? 'Edit' : 'Add a channel')}</h2>
      {!lock && (
        <>
          <p className="muted small">{t(variant.addHint)}</p>
          <Field label={t('Channel')} hint={t(variant.channelHint)}>
            <input className="ltr" inputMode="numeric" value={ref} onChange={(e) => setRef(e.target.value)} placeholder="-1001234567890" autoFocus />
          </Field>
        </>
      )}
      <Field label={t('Button title')}>
        <input value={title} maxLength={64} onChange={(e) => setTitle(e.target.value)} />
      </Field>
      <Field label={t('Your link')} hint={t('An invite link: https://t.me/+…')}>
        <input className="ltr" type="url" inputMode="url" value={url} placeholder="https://t.me/+…" onChange={(e) => setUrl(e.target.value)} />
      </Field>
      {error && <Notice kind="error">{t(error)}</Notice>}
      <div className="actions">
        <button type="button" className="secondary" onClick={onClose}>
          {t('Cancel')}
        </button>
        <button type="button" disabled={busy || incomplete} onClick={() => void send()}>
          {busy ? <Loader2 className="spin" aria-hidden /> : !lock && <Plus aria-hidden />} {t(lock ? 'Save' : 'Check and add')}
        </button>
      </div>
    </dialog>
  )
}
