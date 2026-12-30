// The custom emoji before a button's label.

import { useState } from 'react'
import { Smile, X } from 'lucide-react'
import { EmojiArt } from '../../emoji/EmojiArt'
import { EmojiPicker } from '../../emoji/EmojiPicker'
import { useT } from '../../i18n'
import { useEmojiCall } from '../emojiContext'

export function IconField({ icon, busy, onChange }: { icon: string; busy: boolean; onChange: (id: string) => void }) {
  const { t } = useT()
  const call = useEmojiCall()
  const [picking, setPicking] = useState(false)
  if (!call) return null
  return (
    <div className="kb-icon">
      <span className="field-label">{t('Emoji before the name')}</span>
      <div className="btn-row">
        {icon ? <EmojiArt inline emoji={{ id: icon }} /> : <span className="hint">{t('No emoji')}</span>}
        <button type="button" className="secondary sm" disabled={busy} onClick={() => setPicking(true)}>
          <Smile aria-hidden /> {icon ? t('Change emoji') : t('Choose a premium emoji')}
        </button>
        {icon && (
          <button type="button" className="ghost sm" disabled={busy} onClick={() => onChange('')}>
            <X aria-hidden /> {t('No emoji')}
          </button>
        )}
      </div>
      <EmojiPicker call={call} open={picking} place="button" onPick={(e) => onChange(e.id)} onClose={() => setPicking(false)} />
    </div>
  )
}
