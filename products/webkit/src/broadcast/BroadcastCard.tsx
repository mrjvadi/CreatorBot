import { useState } from 'react'
import { Copy, Forward, Link2, Package, Pause, Pin, Play, Timer, Trash2, Type, XCircle, type LucideIcon } from 'lucide-react'
import { useT } from '@kit/i18n'
import { n, when } from '@kit/lib'
import { Confirm } from '@kit/ui'
import { Delivery } from './Delivery'
import { PostText } from './PostText'
import { StatusPill } from './status'
import type { Kind, Post } from './types'

const KIND: Record<Kind, { icon: LucideIcon; label: string }> = {
  text: { icon: Type, label: 'Text message' },
  copy: { icon: Copy, label: 'Copied message' },
  forward: { icon: Forward, label: 'Forwarded message' },
  code: { icon: Package, label: 'Code {slug}' },
}

export type Actions = {
  stop?: (p: Post) => void
  pause?: (p: Post) => void
  resume?: (p: Post) => void
  remove?: (p: Post) => void
}

/** One row of the history: what it is, how far it got, and what still makes sense to do. */
export function BroadcastCard({ post: p, audience, busy, actions }: { post: Post; audience?: string; busy: boolean; actions: Actions }) {
  const { t } = useT()
  const kind = p.kind ? KIND[p.kind] : undefined
  return (
    <article className="card bc-item">
      <div className="bc-head">
        <div className="bc-id">
          <StatusPill post={p} />
          {kind && (
            <span className="pill">
              <kind.icon aria-hidden /> {t(kind.label, { slug: p.code_slug ?? '' })}
            </span>
          )}
          <span className="muted small">
            #{n(p.id)} · {audience ? t(audience) + ' · ' : ''}{when(p.created_at)}
          </span>
        </div>
      </div>
      <p className="bc-text" dir="auto"><PostText post={p} /></p>
      <Extras post={p} />
      <Delivery post={p} />
      <Buttons post={p} busy={busy} actions={actions} />
    </article>
  )
}

function Extras({ post: p }: { post: Post }) {
  const { t } = useT()
  const minutes = p.auto_delete_minutes ?? 0
  if (!p.button_title && !p.pin && minutes <= 0) return null
  return (
    <div className="bc-pills">
      {p.button_title && <span className="pill"><Link2 aria-hidden /> {p.button_title}</span>}
      {p.pin && <span className="pill"><Pin aria-hidden /> {t('Pinned')}</span>}
      {minutes > 0 && <span className="pill"><Timer aria-hidden /> {t('auto-delete after {n} minutes', { n: n(minutes) })}</span>}
    </div>
  )
}

function Buttons({ post: p, busy, actions }: { post: Post; busy: boolean; actions: Actions }) {
  const { t } = useT()
  const [ask, setAsk] = useState(false)
  const running = p.status === 'queued' || p.status === 'running'
  const stop = actions.stop && (running || p.status === 'paused')
  const pause = actions.pause && running
  const resume = actions.resume && p.status === 'paused'
  const remove = actions.remove && (p.messages ?? 0) > (p.deleted ?? 0) && p.delete_requested_at == null && p.status !== 'awaiting' && p.status !== 'ready'
  if (!stop && !pause && !resume && !remove) return null
  return (
    <div className="bc-actions">
      {pause && <button type="button" className="secondary sm" disabled={busy} onClick={() => actions.pause!(p)}><Pause aria-hidden /> {t('Pause sending')}</button>}
      {resume && <button type="button" className="sm" disabled={busy} onClick={() => actions.resume!(p)}><Play aria-hidden /> {t('Resume')}</button>}
      {stop && <button type="button" className="danger sm" disabled={busy} onClick={() => actions.stop!(p)}><XCircle aria-hidden /> {t('Stop')}</button>}
      {remove && <button type="button" className="ghost sm" disabled={busy} onClick={() => setAsk(true)}><Trash2 aria-hidden /> {t('Delete from chats')}</button>}
      <Confirm
        open={ask}
        title={t('Delete the sent messages')}
        body={t('Every message this broadcast sent is deleted from the users’ chats now. If it is still sending, it stops. Telegram only lets a bot delete messages younger than 48 hours; older ones stay.')}
        confirmLabel={t('Delete them')}
        onClose={() => setAsk(false)}
        onConfirm={() => { setAsk(false); actions.remove!(p) }}
      />
    </div>
  )
}
