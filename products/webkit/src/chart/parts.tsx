// Pieces every chart shares: width tracking, axis maths, the empty state, the
// hidden data table for screen readers and the keyboard model.

import { useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'

export const at = <T,>(a: readonly T[], i: number): T => a[i] as T
export type Fmt = (v: number) => string
export const ident: Fmt = (v) => String(Math.round(v * 100) / 100)
export const SERIES = ['var(--c1)', 'var(--c2)', 'var(--c3)', 'var(--c4)', 'var(--c5)', 'var(--c6)']

export function useWidth<T extends HTMLElement>(): [React.RefObject<T | null>, number] {
  const ref = useRef<T>(null)
  const [w, setW] = useState(0)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const set = () => setW(Math.round(el.getBoundingClientRect().width))
    set()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(set)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  return [ref, w]
}

/** nice upper bound + 4 steps (0 .. max) */
export function niceMax(v: number): number {
  if (!(v > 0)) return 4
  const e = Math.pow(10, Math.floor(Math.log10(v)))
  for (const m of [1, 1.2, 1.6, 2, 2.4, 3, 4, 5, 6, 8, 10]) if (m * e * 1 >= v) return Math.max(4, m * e)
  return 10 * e
}

export function Empty({ text, height }: { text: ReactNode; height: number }) {
  return (
    <div className="cb-empty" style={{ minBlockSize: height }}>
      <span aria-hidden className="cb-empty-bars"><i /><i /><i /><i /></span>
      <span>{text}</span>
    </div>
  )
}

export function SrTable({ caption, rows, head }: { caption: string; rows: [string, string][]; head?: [string, string] }) {
  return (
    <div className="cb-sr">
      <table>
        <caption>{caption}</caption>
        {head && <thead><tr><th scope="col">{head[0]}</th><th scope="col">{head[1]}</th></tr></thead>}
        <tbody>{rows.map(([a, b], i) => <tr key={i}><th scope="row">{a}</th><td>{b}</td></tr>)}</tbody>
      </table>
    </div>
  )
}

/** shared keyboard model: arrows move the active index, Escape clears */
export function useActive(count: number) {
  const [active, setActive] = useState<number | null>(null)
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'Escape') return setActive(null)
    const next = e.key === 'ArrowLeft' || e.key === 'ArrowDown' ? -1 : e.key === 'ArrowRight' || e.key === 'ArrowUp' ? 1 : e.key === 'Home' ? -99 : e.key === 'End' ? 99 : 0
    if (!next) return
    e.preventDefault()
    setActive((a) => {
      if (next === -99) return 0
      if (next === 99) return count - 1
      const cur = a ?? (next > 0 ? -1 : count)
      return Math.min(count - 1, Math.max(0, cur + next))
    })
  }
  return { active, setActive, onKeyDown }
}
