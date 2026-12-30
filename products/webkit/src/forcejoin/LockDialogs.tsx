// Adding a channel lock and changing one: who provides its join link, and its
// limits.

import { useState } from 'react'
import { Loader2, Plus } from 'lucide-react'
import type { Call } from '../api'
import { LinkSource, type Source } from '../features'
import { useT } from '../i18n'
import { MemberChannels } from '../memberbot'
import { LimitsBlock, useLimits } from '../report'
import type { ReportApi } from '../report/api'
import { Field, Notice } from '../ui'
import type { Lock, LockPatch, LocksApi } from './api'
import { useSave } from './useSave'


type AddProps = { api: LocksApi; call: Call; onClose: () => void; onDone: () => void }

export function AddDialog({ api, call, onClose, onDone }: AddProps) {
  const { t } = useT()
  const { busy, error, save } = useSave(onDone)
  const [ref, setRef] = useState('')
  const [title, setTitle] = useState('')
  const [source, setSource] = useState<Source>('bot')
  const [url, setUrl] = useState('')
  const incomplete = !ref.trim() || (source === 'own' && !url.trim())
  const add = () => save(() => api.addLock({ ref: ref.trim(), title: title.trim() || undefined, source, url: source === 'own' ? url.trim() : undefined }))
  return (
    <dialog ref={(d) => { if (d && !d.open) d.showModal() }} onClose={onClose}>
      <h2>{t('Add a channel')}</h2>
      <p className="muted small">{t('First make the bot an admin of the channel or group. It is checked now.')}</p>
      <Field label={t('Channel')} hint={t('@username, a t.me link, or the number (-100…) for a private one.')}>
        <input className="ltr" value={ref} onChange={(e) => setRef(e.target.value)} placeholder="@my_channel" autoFocus />
      </Field>
      <MemberChannels
        call={call}
        onPick={(c) => {
          setRef(String(c.chat_id))
          if (!title) setTitle(c.title)
          // The member bot's link is used as given: this bot may not be able to make one there.
          if (c.url) {
            setSource('own')
            setUrl(c.url)
          }
        }}
      />
      <Field label={t('Button title (optional)')}>
        <input value={title} maxLength={64} onChange={(e) => setTitle(e.target.value)} />
      </Field>
      <LinkSource source={source} onSource={setSource} url={url} onUrl={setUrl} busy={busy} />
      {error && <Notice kind="error">{t(error)}</Notice>}
      <div className="actions">
        <button type="button" className="secondary" onClick={onClose}>
          {t('Cancel')}
        </button>
        <button type="button" disabled={busy || incomplete} onClick={add}>
          {busy ? <Loader2 className="spin" aria-hidden /> : <Plus aria-hidden />} {t('Check and add')}
        </button>
      </div>
    </dialog>
  )
}

type EditProps = { api: LocksApi; reports: ReportApi; lock: Lock; onClose: () => void; onDone: () => void }

export function EditDialog({ api, reports, lock, onClose, onDone }: EditProps) {
  const { t } = useT()
  const { busy, error, save } = useSave(onDone)
  const [title, setTitle] = useState(lock.title)
  const [source, setSource] = useState<Source>(lock.source)
  const [url, setUrl] = useState(lock.source === 'own' ? lock.url : '')
  const subject = `lock:${lock.id}`
  const limits = useLimits(reports, subject)
  // A lock saved earlier without a link may stay so; a new own link needs one.
  const incomplete = source === 'own' && !url.trim() && !(lock.source === 'own' && !lock.url)
  const patch: LockPatch = { title: title.trim(), source, url: source === 'own' ? url.trim() : undefined }
  const stored = lock.source === 'bot'
  return (
    <dialog ref={(d) => { if (d && !d.open) d.showModal() }} onClose={onClose}>
      <h2>{t('Edit')}</h2>
      <Field label={t('Button title')}>
        <input value={title} maxLength={64} onChange={(e) => setTitle(e.target.value)} />
      </Field>
      <LinkSource
        source={source}
        onSource={setSource}
        url={url}
        onUrl={setUrl}
        busy={busy}
        current={stored ? lock.url : undefined}
        onRenew={stored ? () => void save(() => api.patchLock(lock.id, { renew: true })) : undefined}
      />
      <LimitsBlock limits={limits} onRestart={() => void save(async () => void (await reports.restart(subject)))} />
      {error && <Notice kind="error">{t(error)}</Notice>}
      <div className="actions">
        <button type="button" className="secondary" onClick={onClose}>
          {t('Cancel')}
        </button>
        <button
          type="button"
          disabled={busy || incomplete}
          onClick={() =>
            void save(async () => {
              const saved = await api.patchLock(lock.id, patch)
              await limits.save()
              return saved
            })
          }
        >
          {busy && <Loader2 className="spin" aria-hidden />} {t('Save')}
        </button>
      </div>
    </dialog>
  )
}
