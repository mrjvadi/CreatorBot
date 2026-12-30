// Pure moves of a keyboard's items; the server checks the same rules again.

export type Layout = { rows: string[][]; off: string[] }
/** Into a row before the item at `index`, or as a row of its own before row `gap`. */
export type Target = { row: number; index: number } | { gap: number }
export type Step = 'up' | 'down' | 'before' | 'after'

export const DATA = '@data'
export const isOwn = (id: string) => id.startsWith('~')

export const parseLayout = (raw: string): Layout => JSON.parse(raw) as Layout
export const layoutString = (l: Layout): string => JSON.stringify({ rows: l.rows, off: l.off })

export function place(l: Layout, id: string): { row: number; index: number } | undefined {
  for (let row = 0; row < l.rows.length; row++) {
    const index = l.rows[row]!.indexOf(id)
    if (index >= 0) return { row, index }
  }
  return undefined
}

/**
 * The layout with id moved (or brought back) to target; unchanged when the row
 * is full. The data block is always a row of its own.
 */
export function move(l: Layout, id: string, target: Target, max: number): Layout {
  const rows = l.rows.map((r) => r.filter((x) => x !== id))
  const alone = (i: number) => (rows[i] ?? []).includes(DATA)
  if ('gap' in target) {
    rows.splice(target.gap, 0, [id])
  } else {
    const row = rows[target.row]
    if (!row) return l
    const from = place(l, id)
    // Indexes were read before the item left its row.
    const index = from && from.row === target.row && from.index < target.index ? target.index - 1 : target.index
    if (id === DATA || alone(target.row)) {
      rows.splice(index > 0 ? target.row + 1 : target.row, 0, [id])
    } else if (row.length >= max) {
      return l
    } else {
      row.splice(index, 0, id)
    }
  }
  return { rows: rows.filter((r) => r.length > 0), off: l.off.filter((x) => x !== id) }
}

/**
 * One step without dragging. Up and down: an item sharing its row first gets a
 * row of its own on that side; one alone joins the neighbouring row.
 */
export function step(l: Layout, id: string, dir: Step, max: number): Layout {
  const at = place(l, id)
  if (!at) return l
  const row = l.rows[at.row]!
  if (dir === 'before') return at.index === 0 ? l : move(l, id, { row: at.row, index: at.index - 1 }, max)
  if (dir === 'after') return at.index === row.length - 1 ? l : move(l, id, { row: at.row, index: at.index + 2 }, max)
  const by = dir === 'up' ? -1 : 1
  if (row.length > 1) return move(l, id, { gap: dir === 'up' ? at.row : at.row + 1 }, max)
  const next = l.rows[at.row + by]
  if (!next) return l
  const joined = id !== DATA && !next.includes(DATA) && next.length < max
  if (joined) return move(l, id, { row: at.row + by, index: next.length }, max)
  // Over a row it cannot join.
  return move(l, id, { gap: dir === 'up' ? at.row - 1 : at.row + 2 }, max)
}

export const canStep = (l: Layout, id: string, dir: Step, max: number) => layoutString(step(l, id, dir, max)) !== layoutString(l)

/** Taken off: a product button is remembered as off, an own one just leaves. */
export function take(l: Layout, id: string): Layout {
  const rows = l.rows.map((r) => r.filter((x) => x !== id)).filter((r) => r.length > 0)
  return { rows, off: isOwn(id) || l.off.includes(id) ? l.off : [...l.off, id] }
}

/** Puts an item on a row of its own before the trailing rows of `back` items. */
export function append(l: Layout, id: string, back: (id: string) => boolean): Layout {
  let at = l.rows.length
  while (at > 0 && l.rows[at - 1]!.every(back)) at--
  return move(l, id, { gap: at }, 1)
}

/** The step an arrow key asks for in a keyboard drawn in direction `rtl`. */
export function arrowStep(key: string, rtl: boolean): Step | undefined {
  if (key === 'ArrowUp') return 'up'
  if (key === 'ArrowDown') return 'down'
  if (key === 'ArrowLeft') return rtl ? 'after' : 'before'
  if (key === 'ArrowRight') return rtl ? 'before' : 'after'
  return undefined
}

/** Whether a drop at x over an item spanning left..right goes before it. */
export function dropsBefore(x: number, left: number, right: number, rtl: boolean): boolean {
  const middle = (left + right) / 2
  return rtl ? x > middle : x < middle
}
