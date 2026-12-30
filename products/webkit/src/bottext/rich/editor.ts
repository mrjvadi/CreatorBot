// The visual editor on one contenteditable element. Plain typing is left to the
// browser (so IME and phone keyboards work) and read back; everything that
// would bring structure of its own is done here on the model.

import { foreign, offsetOf, pointAt, read, release, render, type Chips } from './dom'
import { History, type Snapshot } from './history'
import { chars, chipify, fromTree, marksAt, newMark, replace, toTree, toggle, type Atom, type Range } from './model'
import { bind } from './events'
import { parse, serialize } from './source'

export type Options = {
  chips: Chips
  known: (name: string) => boolean
  onChange: (source: string) => void
  /** The styles at the cursor. */
  onActive: (tags: string[]) => void
}

export class Editor {
  atoms: Atom[] = []
  source = ''
  selection: Range = { start: 0, end: 0 }
  composing = false
  /** Styles chosen at a bare cursor, for what is typed next. */
  pending: { at: number; tags: string[] } | null = null
  private history: History
  private unbind: () => void

  constructor(
    readonly root: HTMLElement,
    source: string,
    readonly options: Options,
  ) {
    this.history = new History({ source, start: 0, end: 0 })
    this.show(source)
    this.unbind = bind(this)
  }

  destroy() {
    this.unbind()
    release(this.root)
  }

  /** Draws a source that did not come from typing here. */
  show(source: string) {
    this.source = source
    this.atoms = fromTree(parse(source) ?? [])
    this.pending = null
    this.selection = { start: this.atoms.length, end: this.atoms.length }
    this.draw(false)
  }

  set(source: string) {
    if (source === this.source) return
    this.show(source)
    this.history.push({ source, ...this.selection }, false)
  }

  draw(place: boolean) {
    render(this.root, this.atoms, this.options.chips)
    if (place) this.place()
  }

  private place() {
    const s = this.root.ownerDocument.getSelection()
    if (!s) return
    const [a, i] = pointAt(this.root, this.selection.start)
    const [b, j] = pointAt(this.root, this.selection.end)
    s.setBaseAndExtent(a, i, b, j)
  }

  /** Keeps the model's selection in step with the browser's. */
  follow() {
    const s = this.root.ownerDocument.getSelection()
    if (!s?.rangeCount) return
    const r = s.getRangeAt(0)
    if (!this.root.contains(r.startContainer) || !this.root.contains(r.endContainer)) return
    // A caret after the closing break restarts an IME's word on every letter.
    const end = this.root.childNodes.length
    if (r.collapsed && r.startContainer === this.root && r.startOffset === end) s.setBaseAndExtent(this.root, end - 1, this.root, end - 1)
    this.selection = { start: offsetOf(this.root, r.startContainer, r.startOffset), end: offsetOf(this.root, r.endContainer, r.endOffset) }
    if (this.pending && (this.selection.start !== this.pending.at || this.selection.end !== this.pending.at) && !this.composing) this.pending = null
    this.report()
  }

  private report() {
    this.options.onActive(this.pending?.tags ?? marksAt(this.atoms, this.selection).map((m) => m.tag))
  }

  /** Tells the page about the current atoms. */
  commit(typing: boolean) {
    this.source = serialize(toTree(this.atoms))
    this.history.push({ source: this.source, ...this.selection }, typing)
    this.options.onChange(this.source)
    this.report()
  }

  change(atoms: Atom[], selection: Range) {
    this.atoms = atoms
    this.selection = selection
    this.pending = null
    this.draw(true)
    this.commit(false)
  }

  /** Replaces the selection; `marks` default to those at the cursor. */
  insert(piece: Atom[]) {
    const at = this.selection.start + piece.length
    this.change(replace(this.atoms, this.selection, piece), { start: at, end: at })
  }

  insertText(text: string) {
    const marks = marksAt(this.atoms, this.selection).filter((m) => m.tag !== 'a')
    const piece = chars(text.replace(/\r\n?/g, '\n').replaceAll('\ufeff', ''), marks)
    const { atoms, removed } = chipify(replace(this.atoms, this.selection, piece), { start: this.selection.start, end: this.selection.start + piece.length }, this.options.known)
    const at = this.selection.start + piece.length - removed
    this.change(atoms, { start: at, end: at })
  }

  insertValue(kind: 'var' | 'key', name: string) {
    this.insert([{ chip: kind, name, marks: marksAt(this.atoms, this.selection) }])
    this.root.focus()
    this.place()
  }

  insertEmoji(id: string, alt: string) {
    const marks = marksAt(this.atoms, this.selection).filter((m) => m.tag !== 'a')
    if (marks.some((m) => m.tag === 'code' || m.tag === 'pre')) return this.insertText(alt)
    this.insert([{ chip: 'emoji', name: id, alt, marks }])
    this.root.focus()
    this.place()
  }

  toggle(tag: string, href?: string) {
    this.root.focus()
    const { start, end } = this.selection
    if (start === end && !['blockquote', 'pre', 'a'].includes(tag)) {
      const now = this.pending?.tags ?? marksAt(this.atoms, this.selection).map((m) => m.tag)
      this.pending = { at: start, tags: now.includes(tag) ? now.filter((t) => t !== tag) : [...now, tag] }
      this.place()
      this.report()
      return
    }
    this.change(toggle(this.atoms, this.selection, tag, href ? { href } : undefined), this.selection)
  }

  /** Takes in what the browser typed. */
  absorb() {
    const before = this.atoms
    this.atoms = read(this.root)
    const pending = this.pending
    this.follow()
    if (this.composing) return this.commit(true)
    let redraw = foreign(this.root)
    if (pending && this.selection.end > pending.at) {
      const typed = { start: pending.at, end: this.selection.end }
      const marks = pending.tags.map((tag) => marksAt(before, { start: pending.at, end: pending.at }).find((m) => m.tag === tag) ?? newMark(tag))
      this.atoms = this.atoms.map((a, i) => (i >= typed.start && i < typed.end ? { ...a, marks } : a))
      this.pending = null
      redraw = true
    }
    if (this.atoms[this.selection.end - 1]?.c === '}') {
      const made = chipify(this.atoms, { start: Math.max(0, this.selection.end - 104), end: this.selection.end }, this.options.known)
      const at = this.selection.end - made.removed
      redraw ||= made.removed > 0
      this.atoms = made.atoms
      this.selection = { start: at, end: at }
    }
    if (redraw) this.draw(true)
    this.commit(true)
  }

  /** Deletes the selection or a chip as one unit; false leaves it to the browser. */
  remove(forward: boolean): boolean {
    let { start, end } = this.selection
    if (start === end) {
      const at = forward ? start : start - 1
      if (!this.atoms[at]?.chip) return false
      ;[start, end] = [at, at + 1]
    }
    this.change(replace(this.atoms, { start, end }, []), { start, end: start })
    return true
  }

  step(direction: -1 | 1) {
    const to: Snapshot | undefined = this.history.move(direction)
    if (!to) return
    this.show(to.source)
    this.selection = { start: Math.min(to.start, this.atoms.length), end: Math.min(to.end, this.atoms.length) }
    if (direction === -1) this.selection = { start: this.atoms.length, end: this.atoms.length }
    this.place()
    this.options.onChange(to.source)
    this.report()
  }
}
