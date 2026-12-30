// The emoji as buttons in a grid: arrow keys move, Enter chooses. Long lists
// are added a screenful at a time.

import { useEffect, useRef, useState, type KeyboardEvent } from 'react'
import { useT } from '../i18n'
import type { Emoji } from './api'
import { EmojiArt } from './EmojiArt'
import { useInView } from './motion'

const PAGE = 120

type Props = { items: Emoji[]; label: string; onPick: (e: Emoji) => void; onRemove?: (e: Emoji) => void }

export function Grid({ items, label, onPick, onRemove }: Props) {
  const { t } = useT()
  const [shown, setShown] = useState(PAGE)
  const [focus, setFocus] = useState(0)
  const list = useRef<HTMLUListElement>(null)
  const end = useRef<HTMLDivElement>(null)
  const atEnd = useInView(end)
  useEffect(() => {
    if (atEnd) setShown((n) => Math.min(n + PAGE, items.length))
  }, [atEnd, shown, items.length])

  function onKey(e: KeyboardEvent) {
    const cells = Array.from(list.current?.querySelectorAll<HTMLButtonElement>('button') ?? [])
    const at = cells.indexOf(e.target as HTMLButtonElement)
    if (at < 0) return
    if (e.key === 'Delete' && onRemove && items[at]) return onRemove(items[at])
    const top = cells[0]?.parentElement?.offsetTop
    const across = Math.max(1, cells.filter((c) => c.parentElement?.offsetTop === top).length)
    const forward = document.documentElement.dir === 'rtl' ? 'ArrowLeft' : 'ArrowRight'
    const back = forward === 'ArrowLeft' ? 'ArrowRight' : 'ArrowLeft'
    const to = { [forward]: at + 1, [back]: at - 1, ArrowDown: at + across, ArrowUp: at - across, Home: 0, End: cells.length - 1 }[e.key]
    if (to === undefined) return
    e.preventDefault()
    const next = Math.min(Math.max(to, 0), cells.length - 1)
    setFocus(next)
    cells[next]?.focus()
  }

  return (
    <>
      <ul className="em-grid" ref={list} aria-label={label} onKeyDown={onKey}>
        {items.slice(0, shown).map((e, i) => (
          <li key={e.id}>
            <button type="button" className="em-cell" tabIndex={i === focus ? 0 : -1} onClick={() => onPick(e)} onFocus={() => setFocus(i)} aria-label={t('Emoji {emoji}', { emoji: e.alt }) + (e.set ? ` — ${e.set}` : '')}>
              <EmojiArt emoji={e} />
            </button>
          </li>
        ))}
      </ul>
      {shown < items.length && <div ref={end} className="em-more" />}
    </>
  )
}
