// The text as the editor holds it: a flat list of characters and chips, each
// with the styles around it, outermost first. Offsets are positions in it.

import { placeholder, type Element, type Tree } from './source'

export type Mark = { tag: string; id: number; href?: string; lang?: string }
export type Atom =
  | { c: string; chip?: undefined; marks: Mark[] }
  | { c?: undefined; chip: 'var' | 'key'; name: string; marks: Mark[] }
  /** A custom emoji: `name` is its id. */
  | { c?: undefined; chip: 'emoji'; name: string; alt: string; marks: Mark[] }
export type Range = { start: number; end: number }

let ids = 0
export const newMark = (tag: string, extra?: { href?: string; lang?: string }): Mark => ({ tag, id: ++ids, ...extra })

export function chars(text: string, marks: Mark[]): Atom[] {
  return text.split('').map((c) => ({ c, marks }))
}

export function fromTree(tree: Tree, marks: Mark[] = []): Atom[] {
  return tree.flatMap((node): Atom[] => {
    if (node.t === 'text') return chars(node.text, marks)
    if (node.t === 'el') return fromTree(node.children, [...marks, newMark(node.tag, { href: node.href, lang: node.lang })])
    if (node.t === 'emoji') return [{ chip: 'emoji', name: node.id, alt: node.alt, marks }]
    return [{ chip: node.t, name: node.name, marks }]
  })
}

export function toTree(atoms: Atom[]): Tree {
  const root: Tree = []
  const open: { id: number; node: Element }[] = []
  for (const atom of atoms) {
    let same = 0
    while (same < open.length && open[same]!.id === atom.marks[same]?.id) same++
    open.length = same
    for (const m of atom.marks.slice(same)) {
      const node: Element = { t: 'el', tag: m.tag, href: m.href, lang: m.lang, children: [] }
      ;(open[open.length - 1]?.node.children ?? root).push(node)
      open.push({ id: m.id, node })
    }
    const into = open[open.length - 1]?.node.children ?? root
    const last = into[into.length - 1]
    if (atom.chip === 'emoji') into.push({ t: 'emoji', id: atom.name, alt: atom.alt })
    else if (atom.chip) into.push({ t: atom.chip, name: atom.name })
    else if (last?.t === 'text') last.text += atom.c
    else into.push({ t: 'text', text: atom.c })
  }
  return root
}

const has = (a: Atom, tag: string) => a.marks.some((m) => m.tag === tag)
const VERBATIM = ['code', 'pre']
const BLOCKS = ['blockquote', 'pre']

/** The styles in force at a selection: those of every atom in it, or of the one before the cursor. */
export function marksAt(atoms: Atom[], { start, end }: Range): Mark[] {
  if (start === end) {
    const before = atoms[start - 1]
    if (!before || before.c === '\n') return atoms[start]?.marks ?? []
    return before.marks
  }
  const inside = atoms.slice(start, end)
  return (inside[0]?.marks ?? []).filter((m) => inside.every((a) => has(a, m.tag)))
}

/** Widens a range to whole lines, for quotes and code blocks. */
function lines(atoms: Atom[], { start, end }: Range): Range {
  while (start > 0 && atoms[start - 1]!.c !== '\n') start--
  while (end < atoms.length && atoms[end]!.c !== '\n') end++
  return { start, end }
}

/** Adds a mark where Telegram allows it: nothing inside code, no code or quote inside a link. */
function withMark(a: Atom, mark: Mark): Mark[] {
  if (VERBATIM.includes(mark.tag)) {
    const keep = a.marks.filter((m) => m.tag === 'blockquote' && mark.tag === 'code')
    return [...keep, mark]
  }
  if (VERBATIM.some((t) => has(a, t)) || has(a, mark.tag)) return a.marks
  if (mark.tag === 'blockquote') return [mark, ...a.marks]
  if (mark.tag === 'a') return [...a.marks.filter((m) => m.tag === 'blockquote'), mark, ...a.marks.filter((m) => m.tag !== 'blockquote')]
  return [...a.marks, mark]
}

/** Puts a style on a range, or takes it off when the whole range has it. */
export function toggle(atoms: Atom[], range: Range, tag: string, extra?: { href?: string }): Atom[] {
  const on = marksAt(atoms, range).some((m) => m.tag === tag)
  const { start, end } = BLOCKS.includes(tag) ? lines(atoms, range) : range
  if (start === end) return atoms
  const mark = newMark(tag, extra)
  const change = (a: Atom): Atom => ({ ...a, marks: on ? a.marks.filter((m) => m.tag !== tag) : withMark(a, mark) })
  // Telegram draws no custom emoji inside code: there it becomes its plain one.
  const plain = !on && VERBATIM.includes(tag)
  return atoms.flatMap((a, i) => {
    if (i < start || i >= end) return [a]
    return plain && a.chip === 'emoji' ? chars(a.alt, a.marks).map(change) : [change(a)]
  })
}

export function replace(atoms: Atom[], { start, end }: Range, piece: Atom[]): Atom[] {
  return [...atoms.slice(0, start), ...piece, ...atoms.slice(end)]
}

/** Turns the {known_value} and {{service.key}} typed or pasted within a range into chips. */
export function chipify(atoms: Atom[], range: Range, known: (name: string) => boolean): { atoms: Atom[]; removed: number } {
  const out = atoms.slice()
  let removed = 0
  for (let i = range.start; i < Math.min(range.end - removed, out.length); i++) {
    if (out[i]!.c !== '{') continue
    let text = ''
    for (let j = i; j < out.length && j < i + 104 && out[j]!.c !== undefined; j++) text += out[j]!.c
    const found = placeholder(text)
    if (!found || (found.leaf.t === 'var' && !known(found.leaf.name)) || found.leaf.t === 'text' || found.leaf.t === 'emoji') continue
    out.splice(i, found.size, { chip: found.leaf.t, name: found.leaf.name, marks: out[i]!.marks })
    removed += found.size - 1
  }
  return { atoms: out, removed }
}
