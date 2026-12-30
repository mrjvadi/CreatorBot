import { Megaphone } from 'lucide-react'
import { useT } from '../i18n'
import { useLoad } from '../lib'
import { Notice } from '../ui'
import type { Call } from '../api'
import { memberbotApi, type MemberChannel } from './api'

/**
 * The picker's group «کانال‌های ممبر»: the channels the paired member bot can
 * check, one tap each. It shows nothing when there is no member bot (or the
 * bot runs without the bus), so a panel without one looks as it always did.
 */
export function MemberChannels({ call, onPick }: { call: Call; onPick: (c: MemberChannel) => void }) {
  const { t } = useT()
  const [list, reload] = useLoad(() => memberbotApi(call).channels(), [])
  if (list.state === 'loading') return <p className="muted small">{t('Loading…')}</p>
  if (list.state === 'error') {
    return (
      <Notice kind="warn" retry={reload}>
        {t('The member bot’s channels could not be loaded.')}
      </Notice>
    )
  }
  const { enabled, channels, unreachable } = list.data
  if (!enabled || (channels.length === 0 && unreachable.length === 0)) return null
  return (
    <div className="field" role="group" aria-label={t('Member bot channels')}>
      <span className="field-label">{t('Member bot channels')}</span>
      {unreachable.length > 0 && <Notice kind="warn">{t('The member bot did not answer, so its list may be incomplete.')}</Notice>}
      <div className="btn-row" style={{ flexWrap: 'wrap' }}>
        {channels.map((c) => (
          <button key={c.chat_id} type="button" className="secondary sm" disabled={!c.ok} title={c.ok ? undefined : t('The member bot has lost its rights in this channel.')} onClick={() => onPick(c)}>
            <Megaphone /> <bdi>{c.title || c.chat_id}</bdi>
          </button>
        ))}
      </div>
    </div>
  )
}
