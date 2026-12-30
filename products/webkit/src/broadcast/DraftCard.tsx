import { useState } from 'react'
import { CheckCircle2, ExternalLink, Send, XCircle } from 'lucide-react'
import { useT } from '@kit/i18n'
import { when } from '@kit/lib'
import { Confirm } from '@kit/ui'
import { PostText } from './PostText'
import { DRAFT_TTL_MS, type Post, type Source } from './types'
import { useAct } from './useAct'

// The "send the message to the bot" flow: while the draft waits it says where
// to send it; when the bot has it, it shows what arrived and waits for the go.
type Props = {
  post: Post
  source: Source
  /** The named group it goes to; everyone when left out. */
  audience?: string
  botUsername?: string
  reload: () => void
}

export function DraftCard({ post, source, audience, botUsername, reload }: Props) {
  const { t } = useT()
  const [act, busy] = useAct(reload)
  const [confirm, setConfirm] = useState(false)
  const ready = post.status === 'ready'
  const sendLabel = audience ? t('Send to: {group}', { group: t(audience) }) : t('Send to everyone')
  const expiresAt = new Date(new Date(post.created_at).getTime() + DRAFT_TTL_MS).toISOString()
  return (
    <div className="card bc-draft" aria-live="polite">
      <h2 className="bc-h">
        {ready ? <CheckCircle2 aria-hidden /> : <span className="bc-pulse" aria-hidden />} {ready ? t('Message received') : t('Send your message to the bot')}
      </h2>
      {ready ? (
        <>
          <div className="bc-preview" dir="auto"><PostText post={post} /></div>
          <p className="muted small bc-p0">{t('Check it, then send. Nothing goes out before you confirm.')}</p>
        </>
      ) : (
        <>
          <p className="bc-p8">{t('Open the bot chat and send the message you want to broadcast (text, photo, file, anything). This page updates by itself when it arrives.')}</p>
          <p className="muted small bc-p0">
            {t('Waiting for your message…')} {t('The draft expires after 10 minutes without a message.')} ({when(expiresAt)})
          </p>
        </>
      )}
      <div className="btn-row bc-send">
        {ready && (
          <button type="button" disabled={busy} onClick={() => setConfirm(true)}>
            <Send aria-hidden /> {sendLabel}
          </button>
        )}
        {!ready && botUsername && (
          <a className="btn" href={`https://t.me/${botUsername}`} target="_blank" rel="noreferrer">
            <ExternalLink aria-hidden /> {t('Open the bot')}
          </a>
        )}
        <button type="button" className="secondary" disabled={busy} onClick={() => void act(() => source.cancel(post.id), 'Draft cancelled')}>
          <XCircle aria-hidden /> {t('Cancel draft')}
        </button>
      </div>
      <Confirm
        open={confirm}
        title={audience ? sendLabel : t('Send to all members')}
        body={audience ? t('Sent messages cannot be taken back.') : t('This message goes to everyone who has talked to the bot and cannot be taken back.')}
        confirmLabel={t('Send')}
        onClose={() => setConfirm(false)}
        onConfirm={() => { setConfirm(false); void act(() => source.confirm!(post.id), 'Queued for sending') }}
      />
    </div>
  )
}
