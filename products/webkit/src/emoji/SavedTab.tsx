import { useState } from 'react'
import { Trash2 } from 'lucide-react'
import { useT } from '../i18n'
import { Empty } from '../ui/feedback'
import { emojiError } from './errors'
import type { Emoji, EmojiApi } from './api'
import { Grid } from './Grid'

type Props = { api: EmojiApi; items: Emoji[]; on: boolean; onPick: (e: Emoji) => void; onGone: (id: string) => void }

export function SavedTab({ api, items, on, onPick, onGone }: Props) {
  const { t } = useT()
  const [removing, setRemoving] = useState(false)
  const [error, setError] = useState('')
  const remove = (e: Emoji) => {
    setError('')
    api.remove(e.id).then(() => onGone(e.id), (x) => setError(emojiError(x)))
  }
  if (!items.length)
    return <Empty title={t('No emoji saved yet')}>
        <p className="hint">{on ? t('Send your bot a message with premium emoji; they appear here.') : t('The emoji library is switched off in the features.')}</p>
      </Empty>
  return (
    <>
      <div className="em-tools">
        <p className="hint">{removing ? t('Press an emoji to remove it from the library.') : t('From your messages and sets.')}</p>
        <button type="button" className="ghost sm" aria-pressed={removing} onClick={() => setRemoving(!removing)}>
          <Trash2 aria-hidden /> {removing ? t('Done') : t('Remove some')}
        </button>
      </div>
      {error && <p className="field-error" role="alert">{t(error)}</p>}
      <Grid items={items} label={t('Saved emoji')} onPick={removing ? remove : onPick} onRemove={remove} />
    </>
  )
}
