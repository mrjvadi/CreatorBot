import { useState } from 'react'
import { AlertTriangle, Ban, CheckCircle2, Megaphone } from 'lucide-react'
import { useT } from '@kit/i18n'
import { n } from '@kit/lib'
import { Confirm, Empty, StatTile } from '@kit/ui'
import { BroadcastCard, type Actions } from './BroadcastCard'
import type { Listing, Post, Source } from './types'
import { useAct } from './useAct'

/** The totals and every earlier post, with what can still be done to each. */
export function History({ posts, audiences, source, canSend, reload }: { posts: Post[]; audiences: Listing['audiences']; source: Source; canSend: boolean; reload: () => void }) {
  const { t } = useT()
  const [act, busy] = useAct(reload)
  const [stopping, setStopping] = useState<Post | null>(null)
  const { pause, resume, deleteMessages } = source
  const actions: Actions = canSend ? {
    stop: setStopping,
    pause: pause && ((p) => void act(() => pause(p.id), 'Sending paused')),
    resume: resume && ((p) => void act(() => resume(p.id), 'Queued for sending')),
    remove: deleteMessages && ((p) => void act(() => deleteMessages(p.id), 'Deletion started')),
  } : {}
  const sum = (of: (p: Post) => number) => n(posts.reduce((a, p) => a + of(p), 0))
  return (
    <>
      {posts.length > 0 && (
        <div className="tiles">
          <StatTile icon={Megaphone} label={t('Broadcasts')} value={n(posts.length)} />
          <StatTile icon={CheckCircle2} tone="teal" label={t('Delivered')} value={sum((p) => p.sent)} />
          <StatTile icon={Ban} tone="amber" label={t('Blocked the bot')} value={sum((p) => p.blocked)} />
          <StatTile icon={AlertTriangle} tone="danger" label={t('Failed')} value={sum((p) => p.failed)} />
        </div>
      )}
      <h2 className="bc-section">{t('Previous messages')}</h2>
      {posts.length === 0 && (
        <Empty title={t('No message sent yet')} icon={Megaphone}>
          <p className="muted small">{t('Messages you send appear here with their delivery progress.')}</p>
        </Empty>
      )}
      <div className="bc-list">
        {posts.map((p) => <BroadcastCard key={p.id} post={p} busy={busy} actions={actions} audience={audiences?.find((a) => a.key === p.audience)?.label} />)}
      </div>
      <Confirm
        open={stopping !== null}
        title={t('Stop sending')}
        body={t('Messages already sent stay; the rest are not sent.')}
        confirmLabel={t('Stop it')}
        onClose={() => setStopping(null)}
        onConfirm={() => { const p = stopping; setStopping(null); if (p) void act(() => source.cancel(p.id), 'Stopped') }}
      />
    </>
  )
}
