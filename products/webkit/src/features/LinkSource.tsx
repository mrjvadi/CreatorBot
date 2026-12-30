// Who provides a channel's join link (products/kit/joinlink): the bot, or the
// admin. The link field is there only for the admin's own link.

import { useId } from 'react'
import { Loader2, RefreshCw } from 'lucide-react'
import { useT } from '../i18n'
import { CopyButton, Field } from '../ui'
import type { Source } from './linkSource'
import './linksource.css'

type Props = {
  source: Source
  onSource: (s: Source) => void
  url: string
  onUrl: (url: string) => void
  /** The bot's link as stored; shown under the bot choice. */
  current?: string
  /** Offers «a new link» for a stored bot link. */
  onRenew?: () => void
  busy?: boolean
  /** The link must ask for approval (join requests). */
  requests?: boolean
  error?: string
}

export function LinkSource({ source, onSource, url, onUrl, current, onRenew, busy, requests, error }: Props) {
  const { t } = useT()
  const name = useId()
  const choice = (value: Source, title: string, hint: string) => (
    <label className="linksrc-choice">
      <input type="radio" name={name} checked={source === value} disabled={busy} onChange={() => onSource(value)} />
      <span>
        <strong>{title}</strong>
        <span className="hint">{hint}</span>
      </span>
    </label>
  )
  return (
    <fieldset className="linksrc">
      <legend>{t('Join link of the channel')}</legend>
      {choice('bot', t('The bot makes the join link'), t('It needs the right to invite users. A public channel without it gets its public address.'))}
      {choice('own', t('I give the join link myself'), t('The bot makes nothing and never changes your link.'))}
      {source === 'own' && (
        <Field label={t('Your link')} hint={requests ? t('It must start with https://t.me/ and ask for approval (join request).') : t('It must start with https://t.me/ and lead to this channel.')}>
          <input className="ltr" type="url" inputMode="url" value={url} disabled={busy} placeholder="https://t.me/+…" onChange={(e) => onUrl(e.target.value)} />
        </Field>
      )}
      {source === 'bot' && (current || onRenew) && (
        <div className="linksrc-current">
          {current && (
            <>
              <bdi dir="ltr">{current}</bdi>
              <CopyButton text={current} />
            </>
          )}
          {onRenew && (
            <button type="button" className="secondary" disabled={busy} onClick={onRenew}>
              {busy ? <Loader2 className="spin" aria-hidden /> : <RefreshCw aria-hidden />} {t('Make a new join link')}
            </button>
          )}
        </div>
      )}
      {error && (
        <p className="field-error" role="alert">
          {t(error)}
        </p>
      )}
    </fieldset>
  )
}
