// Dragging with a mouse or a held finger. Where a drop would land is read from
// data-kb-* attributes under the pointer.

import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from 'react'
import { dropsBefore, type Target } from './layout'

const HOLD_MS = 220
const SLOP = 6

export type Drop = Target | 'shelf' | undefined
export type Dragging = { id: string; x: number; y: number; drop: Drop }

export function dropAt(x: number, y: number, dragged: string, rtl: boolean): Drop {
  const hit = document.elementFromPoint(x, y)?.closest<HTMLElement>('[data-kb-cell],[data-kb-gap],[data-kb-row],[data-kb-shelf]')
  if (!hit) return undefined
  const d = hit.dataset
  if (d.kbShelf !== undefined) return 'shelf'
  if (d.kbGap !== undefined) return { gap: Number(d.kbGap) }
  if (d.kbRow !== undefined) return { row: Number(d.kbRow), index: Number(d.kbSize) }
  const [row, index] = d.kbCell!.split(',').map(Number) as [number, number]
  if (d.kbId === dragged) return undefined
  const box = hit.getBoundingClientRect()
  return { row, index: dropsBefore(x, box.left, box.right, rtl) ? index : index + 1 }
}

export function useDrag(rtl: boolean, onDrop: (id: string, drop: Exclude<Drop, undefined>) => void) {
  const [dragging, setDragging] = useState<Dragging>()
  const stop = useRef<() => void>(() => {})
  // A drag must not end in the press that opens the editor.
  const dragged = useRef(false)
  useEffect(() => () => stop.current(), [])

  function start(id: string, e: ReactPointerEvent) {
    if (e.button !== 0) return
    stop.current()
    dragged.current = false
    const from = { x: e.clientX, y: e.clientY }
    const touch = e.pointerType !== 'mouse'
    let active = false
    let drop: Drop
    const begin = (x: number, y: number) => {
      active = dragged.current = true
      drop = dropAt(x, y, id, rtl)
      setDragging({ id, x, y, drop })
    }
    // A finger must rest first, so a swipe still scrolls the page.
    const hold = touch ? window.setTimeout(() => begin(from.x, from.y), HOLD_MS) : undefined
    const move = (ev: PointerEvent) => {
      const far = Math.hypot(ev.clientX - from.x, ev.clientY - from.y) > SLOP
      if (active) begin(ev.clientX, ev.clientY)
      else if (far && touch) end()
      else if (far) begin(ev.clientX, ev.clientY)
    }
    const scroll = (ev: TouchEvent) => active && ev.cancelable && ev.preventDefault()
    const key = (ev: KeyboardEvent) => ev.key === 'Escape' && end()
    const up = () => {
      if (active && drop !== undefined) onDrop(id, drop)
      end()
    }
    function end() {
      window.clearTimeout(hold)
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', up)
      window.removeEventListener('pointercancel', end)
      window.removeEventListener('touchmove', scroll)
      window.removeEventListener('keydown', key)
      setDragging(undefined)
      // The click of this release comes first; later ones, a keyboard's too, count.
      window.setTimeout(() => (dragged.current = false))
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', up)
    window.addEventListener('pointercancel', end)
    window.addEventListener('touchmove', scroll, { passive: false })
    window.addEventListener('keydown', key)
    stop.current = end
  }

  return { dragging, start, dragged }
}
