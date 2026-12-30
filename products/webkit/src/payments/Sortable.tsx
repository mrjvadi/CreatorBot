// A row the owner can move: up and down buttons for everybody, dragging with a
// mouse on top of them (touch screens have no HTML drag).
import { useState, type DragEvent, type ReactNode } from 'react'
import { ChevronDown, ChevronUp, GripVertical } from 'lucide-react'
import { useT } from '../i18n'

export function useSortable(move: (from: number, to: number) => void) {
  const [from, setFrom] = useState<number | null>(null)
  const [over, setOver] = useState<number | null>(null)
  const end = () => {
    setFrom(null)
    setOver(null)
  }
  return (index: number) => ({
    over: over === index && from !== index,
    onDragStart: (e: DragEvent) => {
      e.dataTransfer.effectAllowed = 'move'
      e.dataTransfer.setData('text/plain', String(index))
      setFrom(index)
    },
    onDragOver: (e: DragEvent) => {
      if (from === null) return
      e.preventDefault()
      setOver(index)
    },
    onDrop: (e: DragEvent) => {
      e.preventDefault()
      if (from !== null) move(from, index)
      end()
    },
    onDragEnd: end,
  })
}

export type Drag = ReturnType<ReturnType<typeof useSortable>>

export function SortableRow({ drag, index, count, name, onMove, disabled, children }: {
  drag: Drag
  index: number
  count: number
  name: string
  onMove: (from: number, to: number) => void
  disabled: boolean
  children: ReactNode
}) {
  const { t } = useT()
  const { over, ...handlers } = drag
  return (
    <li className={'pay-row' + (over ? ' over' : '')} {...(disabled ? {} : handlers)}>
      {!disabled && (
        <span className="pay-move">
          <span className="pay-grip" draggable aria-hidden title={t('Drag to move')}>
            <GripVertical size={16} />
          </span>
          <span className="pay-arrows">
            <button type="button" className="ghost icon" disabled={index === 0} onClick={() => onMove(index, index - 1)} aria-label={t('Move {name} higher', { name })}>
              <ChevronUp />
            </button>
            <button type="button" className="ghost icon" disabled={index === count - 1} onClick={() => onMove(index, index + 1)} aria-label={t('Move {name} lower', { name })}>
              <ChevronDown />
            </button>
          </span>
        </span>
      )}
      {children}
    </li>
  )
}
