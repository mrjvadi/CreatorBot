import { useState, type ReactNode } from 'react'
import { Eye, Loader2, Megaphone, Pin, Send } from 'lucide-react'
import { useT } from '@kit/i18n'
import { n } from '@kit/lib'
import { Chip, Confirm, Notice } from '@kit/ui'
import { buttonOK, clean, complete, emptyDraft, sent, waits } from './draft'
import { Kinds } from './Kinds'
import { ButtonFields, SendOptions, TextFields } from './MessageFields'
import type { Audience, Draft, Kind, Source } from './types'
import { useAct } from './useAct'

export type ComposerOptions = {
  /** Kinds of post the bot can send; text when left out. */
  kinds?: Kind[]
  /** HTML, pin and auto-delete switches. */
  sendOptions?: boolean
  /** The bot's own block for kind "code". */
  codePicker?: (value: string, pick: (slug: string) => void) => ReactNode
}

type Props = ComposerOptions & { source: Source; audiences?: Audience[]; blocked?: string; reload: () => void }

export function Composer({ source, audiences, blocked, reload, kinds = ['text'], sendOptions = false, codePicker }: Props) {
  const { t } = useT()
  const [d, setDraft] = useState<Draft>(emptyDraft)
  const [confirm, setConfirm] = useState(false)
  const [act, busy] = useAct(reload)
  const change = (p: Partial<Draft>) => setDraft((old) => ({ ...old, ...p }))
  const count = audiences?.find((a) => a.key === d.audience)?.count
  const ready = complete(d) && count !== 0 && !blocked
  async function send() {
    setConfirm(false)
    if (await act(() => source.send(clean(d)), waits(d) ? 'Waiting for your message…' : 'Queued for sending')) setDraft(sent)
  }
  return (
    <fieldset disabled={busy} className="card bc-composer">
      <div className="card-head">
        <h2 className="bc-h"><span className="row-ico violet" aria-hidden><Megaphone /></span> {t('New message')}</h2>
      </div>
      {audiences && (
        <div className="chips bc-audiences" role="group" aria-label={t('Audience')}>
          {audiences.filter((a) => !a.hidden).map((a) => <Chip key={a.key} pressed={d.audience === a.key} count={a.count} onClick={() => change({ audience: a.key })}>{t(a.label)}</Chip>)}
        </div>
      )}
      {kinds.length > 1 && <Kinds offered={kinds} value={d.kind} onPick={(kind) => change({ kind })} />}
      {d.kind === 'text' && <TextFields draft={d} change={change} html={sendOptions} />}
      {d.kind === 'code' && codePicker?.(d.code, (code) => change({ code }))}
      <ButtonFields draft={d} change={change} />
      {sendOptions && <SendOptions draft={d} change={change} />}
      {blocked && <Notice kind="info">{t(blocked)}</Notice>}
      <div className="btn-row bc-send">
        {source.preview && (
          <button type="button" className="secondary" disabled={!complete(d)} onClick={() => void act(() => source.preview!(clean(d)), source.previewDone ?? 'Sent to you in Telegram')}>
            <Eye aria-hidden /> {t('Preview to me')}
          </button>
        )}
        <button type="button" disabled={!ready} onClick={() => (waits(d) ? void send() : setConfirm(true))}>
          {busy ? <Loader2 className="spin" aria-hidden /> : d.pin && !waits(d) ? <Pin aria-hidden /> : <Send aria-hidden />}{' '}
          {waits(d) ? t('Wait for my message') : count === undefined ? t('Send to everyone') : t('Send to {n} people', { n: n(count) })}
        </button>
        {!buttonOK(d) && <span className="muted small">{t('A button needs both a title and a link.')}</span>}
      </div>
      <Confirm
        open={confirm}
        title={count === undefined ? t('Send to all members') : t('Send to {n} people?', { n: n(count) })}
        body={t('Sent messages cannot be taken back.')}
        confirmLabel={t('Send')}
        onClose={() => setConfirm(false)}
        onConfirm={() => void send()}
      />
    </fieldset>
  )
}
