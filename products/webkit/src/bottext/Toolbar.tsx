import { useState, type MouseEvent, type PointerEvent } from 'react'
import { Bold, Code, EyeOff, Italic, Link2, Quote, Smile, SquareCode, Strikethrough, Underline } from 'lucide-react'
import { useT } from '../i18n'
import { Prompt } from '../ui/dialog'
import { isWebAddress } from './edit'

const STYLES = [
  { label: 'Bold', icon: Bold, tag: 'b' },
  { label: 'Italic', icon: Italic, tag: 'i' },
  { label: 'Underline', icon: Underline, tag: 'u' },
  { label: 'Strikethrough', icon: Strikethrough, tag: 's' },
  { label: 'Spoiler', icon: EyeOff, tag: 'spoiler' },
  { label: 'Copyable code', icon: Code, tag: 'code' },
  { label: 'Code block', icon: SquareCode, tag: 'pre' },
  { label: 'Quote', icon: Quote, tag: 'blockquote' },
]

type Props = {
  active: string[]
  onToggle: (tag: string, href?: string) => void
  /** Opens the custom emoji picker; absent where the product has none. */
  onEmoji?: () => void
}

export function Toolbar({ active, onToggle, onEmoji }: Props) {
  const { t } = useT()
  const [asking, setAsking] = useState(false)
  const [bad, setBad] = useState(false)
  // The press must not take the selection out of the text.
  const keep = (e: PointerEvent | MouseEvent) => e.preventDefault()
  const link = () => {
    setBad(false)
    if (active.includes('a')) onToggle('a')
    else setAsking(true)
  }
  return (
    <>
      <div className="bt-toolbar" role="toolbar" aria-label={t('Text styles')}>
        {STYLES.map((s) => (
          <button key={s.tag} type="button" className="ghost icon" title={t(s.label)} aria-label={t(s.label)} aria-pressed={active.includes(s.tag)} onPointerDown={keep} onMouseDown={keep} onClick={() => onToggle(s.tag)}>
            <s.icon aria-hidden />
          </button>
        ))}
        <button type="button" className="ghost icon" title={t('Insert a link')} aria-label={t('Insert a link')} aria-pressed={active.includes('a')} onPointerDown={keep} onMouseDown={keep} onClick={link}>
          <Link2 aria-hidden />
        </button>
        {onEmoji && (
          <button type="button" className="ghost icon" title={t('Choose a premium emoji')} aria-label={t('Choose a premium emoji')} onPointerDown={keep} onMouseDown={keep} onClick={onEmoji}>
            <Smile aria-hidden />
          </button>
        )}
      </div>
      {bad && <p className="field-error" role="alert">{t('A link must start with https://')}</p>}
      <Prompt
        open={asking}
        title={t('Insert a link')}
        body={t('Select the words first, then give the address.')}
        label={t('Address (https://…)')}
        placeholder="https://t.me/…"
        confirmLabel={t('Add link')}
        onClose={() => setAsking(false)}
        onConfirm={(url) => {
          setAsking(false)
          const address = url.trim()
          if (isWebAddress(address)) onToggle('a', address)
          else setBad(true)
        }}
      />
    </>
  )
}
