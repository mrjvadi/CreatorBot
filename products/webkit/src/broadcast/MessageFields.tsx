import { useT } from '@kit/i18n'
import { n } from '@kit/lib'
import { Field, Switch } from '@kit/ui'
import { EmojiText } from '../emoji/EmojiText'
import { takesButton } from './draft'
import { withEmoji } from './PostText'
import { MAX_TEXT, type Draft } from './types'

type Props = { draft: Draft; change: (p: Partial<Draft>) => void }

export function TextFields({ draft: d, change, html }: Props & { html: boolean }) {
  const { t } = useT()
  // A textarea cannot draw an emoji, so a message that carries some is shown under it.
  const drawn = html && d.parseHTML ? withEmoji(d.text) : null
  return (
    <>
      <Field label={t('Text')} hint={t('{a} of {b} characters', { a: n(d.text.length), b: n(MAX_TEXT) })}>
        <textarea rows={5} maxLength={MAX_TEXT} value={d.text} onChange={(e) => change({ text: e.target.value })} />
      </Field>
      {drawn && (
        <div className="bc-preview" dir="auto" aria-label={t('Preview')}>
          <EmojiText {...drawn} />
        </div>
      )}
      {html && (
        <div className="rows">
          <Switch checked={d.parseHTML} onChange={(parseHTML) => change({ parseHTML })} label={t('Send as HTML')} hint={t('Off: the text arrives exactly as typed, so < and & are safe. On: tags like <b> and <a> are formatting.')} />
        </div>
      )}
    </>
  )
}

export function ButtonFields({ draft: d, change }: Props) {
  const { t } = useT()
  if (!takesButton(d)) return null
  return (
    <div className="field-row bc-btn-row">
      <Field label={t('Button title (optional)')}>
        <input value={d.buttonTitle} maxLength={64} onChange={(e) => change({ buttonTitle: e.target.value })} placeholder={t('e.g. Our channel')} />
      </Field>
      <Field label={t('Button link')} hint={t('https://t.me/… or tg://')}>
        <input className="ltr" value={d.buttonURL} maxLength={512} inputMode="url" onChange={(e) => change({ buttonURL: e.target.value })} placeholder="https://t.me/…" />
      </Field>
    </div>
  )
}

export function SendOptions({ draft: d, change }: Props) {
  const { t } = useT()
  return (
    <div className="bc-options rows">
      <Switch checked={d.pin} onChange={(pin) => change({ pin })} label={t('Pin in the user’s chat')} hint={t('The message is pinned for each person. If pinning fails for someone the message is still delivered.')} />
      <div className="row-item">
        <label className="text" htmlFor="bc-autodel">
          {t('Auto-delete after (minutes)')}
          <span className="hint muted small">{t('0 keeps it; at most 2880')}</span>
        </label>
        <input id="bc-autodel" className="bc-num" type="number" min={0} max={2880} inputMode="numeric" value={d.autoDelete}
          onChange={(e) => change({ autoDelete: Math.max(0, Math.min(2880, parseInt(e.target.value, 10) || 0)) })} />
      </div>
    </div>
  )
}
