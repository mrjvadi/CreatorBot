import { Pencil } from 'lucide-react'
import { EmojiArt } from '../../emoji/EmojiArt'
import { useT } from '../../i18n'
import type { Preview, ScreenItem, ScreenKey, View } from '../api'
import type { Selection } from '../edit'
import { Tree } from './Tree'

type Props = {
  view: View
  preview: Preview
  screen: ScreenItem | undefined
  textKey: string
  editing: boolean
  selected: Selection
  onSelect: (s: Selection) => void
  onPress: (k: ScreenKey) => void
  onLink: (address: string) => void
}

/** The label of a button as the demo shows it, or null when it is hidden. */
export function labelOf(preview: Preview, key: ScreenKey): string | null {
  if (key.label !== undefined) return key.label
  const b = preview.buttons[key.key]
  return !b || b.hidden ? null : b.label
}

export function Bubble({ view, preview, screen, textKey, editing, selected, onSelect, onPress, onLink }: Props) {
  const { t } = useT()
  const item = view.texts.find((x) => x.key === textKey)
  const shown = preview.texts[textKey]
  if (!item || !shown) return null
  const picked = (kind: Selection['kind'], key: string) => editing && selected.kind === kind && selected.key === key
  return (
    <div className="bt-msg bt-bot">
      <div className={'bt-bubble' + (editing ? ' editable' : '') + (picked('text', textKey) ? ' picked' : '')} onClick={editing ? () => onSelect({ kind: 'text', key: textKey }) : undefined}>
        <div className="bt-body" dir="auto">
          <Tree nodes={shown.nodes} vars={item.vars} editing={editing} onLink={onLink} />
        </div>
        {editing && (
          <button type="button" className="bt-pencil" aria-label={t('Edit «{name}»', { name: item.title })} onClick={(e) => { e.stopPropagation(); onSelect({ kind: 'text', key: textKey }) }}>
            <Pencil aria-hidden />
          </button>
        )}
      </div>
      {screen && !screen.reply && <Keys preview={preview} rows={screen.rows} picked={(k) => picked('button', k)} onKey={(k) => (editing && k.label === undefined ? onSelect({ kind: 'button', key: k.key, screen: screen.id }) : onPress(k))} />}
    </div>
  )
}

export function Keys({ preview, rows, picked, onKey }: { preview: Preview; rows: ScreenKey[][]; picked: (key: string) => boolean; onKey: (k: ScreenKey) => void }) {
  return (
    <div className="bt-keys">
      {rows.map((row, i) => (
        <div key={i} className="bt-row">
          {row.map((k) => {
            const label = labelOf(preview, k)
            return label === null ? null : (
              <button key={k.key} type="button" dir="auto" className={'bt-key' + (k.style ? ' ' + k.style : '') + (picked(k.key) ? ' picked' : '')} onClick={() => onKey(k)}>
                {k.icon && <EmojiArt inline emoji={{ id: k.icon }} />}
                {label}
              </button>
            )
          })}
        </div>
      ))}
    </div>
  )
}
