// A keyboard of buttons as Telegram draws it: left to right, first button
// first. Drag a button, or pick it up with space and move it with the arrows.
// What a button looks like is the caller's.

import { useState, type KeyboardEvent, type ReactNode } from 'react'
import { useT } from '../../i18n'
import { arrowStep, place, step, type Layout } from './layout'
import type { useDrag } from './useDrag'

/** Telegram keeps the order of a row in right-to-left languages too. */
export const KEYBOARD_RTL = false

export type Cell = { className: (string | false | undefined)[]; content: ReactNode }

type Props = {
  layout: Layout
  max: number
  open: string
  empty: string
  drag: ReturnType<typeof useDrag>
  name: (id: string) => string
  cell: (id: string) => Cell
  onOpen: (id: string) => void
  onLayout: (l: Layout) => void
}

export function KeyGrid({ layout, max, open, empty, drag, name, cell, onOpen, onLayout }: Props) {
  const { t } = useT()
  const [held, setHeld] = useState<{ id: string; before: Layout }>()
  const [said, setSaid] = useState('')
  const drop = drag.dragging?.drop
  const gap = (i: number) => (
    <div className={'kb-gap' + (typeof drop === 'object' && 'gap' in drop && drop.gap === i ? ' over' : '')} data-kb-gap={i} aria-hidden />
  )

  const announce = (id: string, l: Layout) => {
    const at = place(l, id)
    if (at) setSaid(t('«{name}»: row {row}, place {place}', { name: name(id), row: at.row + 1, place: at.index + 1 }))
  }
  // A move draws rows anew, so the button to keep the focus is found again.
  const refocus = (el: HTMLElement, id: string) => {
    const grid = el.closest('.kb-grid')
    requestAnimationFrame(() => grid?.querySelector<HTMLButtonElement>(`[data-kb-id="${id}"]`)?.focus())
  }
  function key(e: KeyboardEvent<HTMLButtonElement>, id: string) {
    const carrying = held?.id === id
    if (e.key === ' ') {
      e.preventDefault()
      setHeld(carrying ? undefined : { id, before: layout })
      setSaid(carrying ? t('Put down') : t('Picked up «{name}». Move with the arrows, space to put down, escape to undo.', { name: name(id) }))
      return
    }
    if (!carrying) return
    if (e.key === 'Escape') {
      e.preventDefault()
      refocus(e.currentTarget, id)
      onLayout(held.before)
      setHeld(undefined)
      setSaid(t('Moved back'))
      return
    }
    const dir = arrowStep(e.key, KEYBOARD_RTL)
    if (!dir) return
    e.preventDefault()
    const next = step(layout, id, dir, max)
    refocus(e.currentTarget, id)
    onLayout(next)
    announce(id, next)
  }

  return (
    <div className={'kb-grid' + (drag.dragging ? ' dragging' : '')} dir={KEYBOARD_RTL ? 'rtl' : 'ltr'}>
      <span className="sr-only" role="status">{said}</span>
      {layout.rows.map((row, r) => (
        <div key={row.join()}>
          {gap(r)}
          <div className="kb-row" data-kb-row={r} data-kb-size={row.length}>
            {row.map((id, i) => {
              const before = typeof drop === 'object' && 'row' in drop && drop.row === r
              const mark = before && drop.index === i ? ' drop-before' : before && drop.index === i + 1 && i === row.length - 1 ? ' drop-after' : ''
              const shown = cell(id)
              const cls = ['kb-key', ...shown.className, open === id && 'open', (drag.dragging?.id === id || held?.id === id) && 'lifted']
              return (
                <button
                  key={id}
                  type="button"
                  className={cls.filter(Boolean).join(' ') + mark}
                  data-kb-cell={`${r},${i}`}
                  data-kb-id={id}
                  aria-expanded={open === id}
                  aria-roledescription={t('Button you can move')}
                  onPointerDown={(e) => drag.start(id, e)}
                  onContextMenu={(e) => e.preventDefault()}
                  onKeyDown={(e) => key(e, id)}
                  onKeyUp={(e) => e.key === ' ' && e.preventDefault()}
                  onBlur={() => held?.id === id && !drag.dragging && window.setTimeout(() => document.activeElement?.getAttribute('data-kb-id') !== id && setHeld(undefined), 50)}
                  onClick={() => !drag.dragged.current && onOpen(open === id ? '' : id)}
                >
                  {shown.content}
                </button>
              )
            })}
          </div>
        </div>
      ))}
      {gap(layout.rows.length)}
      {layout.rows.length === 0 && <p className="hint kb-empty">{empty}</p>}
    </div>
  )
}
