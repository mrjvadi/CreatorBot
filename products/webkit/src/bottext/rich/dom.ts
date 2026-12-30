// Atoms to elements and back. Elements are made one by one and text is set as
// text: nothing is ever parsed as markup. Reading takes characters, our chips
// and known styles; whatever else a browser left behind counts for its text.

import { mountEmoji } from '../../emoji/art'
import { newMark, toTree, type Atom, type Mark } from './model'
import type { Tree } from './source'

export type Chips = (kind: 'var' | 'key', name: string) => { label: string; required: boolean; unknown: boolean }

/** Holds the cursor beside a chip; never part of the text. */
export const GUARD = '\ufeff'

const ELEMENT: Record<string, string> = { spoiler: 'span', a: 'span' }
const BROWSER: Record<string, string> = { B: 'b', STRONG: 'b', I: 'i', EM: 'i', U: 'u', S: 's', STRIKE: 's', DEL: 's' }

function chip(doc: Document, kind: 'var' | 'key', name: string, chips: Chips): HTMLElement {
  const info = chips(kind, name)
  const el = doc.createElement('span')
  el.className = 'bt-chip' + (info.required ? ' required' : '') + (info.unknown ? ' unknown' : '')
  el.setAttribute('contenteditable', 'false')
  el.setAttribute(`data-${kind}`, name)
  el.title = kind === 'var' ? `{${name}}` : `{{${name}}}`
  el.textContent = info.label
  return el
}

function emoji(doc: Document, id: string, alt: string, drawn: Drawn): HTMLElement {
  const el = doc.createElement('span')
  el.className = 'bt-chip-emoji'
  el.setAttribute('contenteditable', 'false')
  el.setAttribute('data-emoji', id)
  el.setAttribute('data-alt', alt)
  const art = doc.createElement('span')
  art.className = 'em-art inline'
  el.appendChild(art)
  // The same drawing as everywhere else; the id and alt stay on the chip.
  drawn.push(mountEmoji(art, { id, alt }))
  return el
}

/** What takes down the pictures of each field's chips. */
type Drawn = (() => void)[]
const pictures = new WeakMap<Node, Drawn>()

export function release(root: Node) {
  pictures.get(root)?.forEach((stop) => stop())
  pictures.delete(root)
}

function build(doc: Document, into: Node, tree: Tree, chips: Chips, drawn: Drawn) {
  tree.forEach((node, i) => {
    if (node.t === 'text') into.appendChild(doc.createTextNode(node.text))
    else if (node.t === 'el') {
      const el = doc.createElement(ELEMENT[node.tag] ?? node.tag)
      el.setAttribute('data-m', node.tag)
      if (node.href) el.setAttribute('data-href', node.href)
      if (node.href) el.title = node.href
      if (node.lang) el.setAttribute('data-lang', node.lang)
      build(doc, el, node.children, chips, drawn)
      into.appendChild(el)
    } else {
      if (tree[i - 1]?.t !== 'text') into.appendChild(doc.createTextNode(GUARD))
      into.appendChild(node.t === 'emoji' ? emoji(doc, node.id, node.alt, drawn) : chip(doc, node.t, node.name, chips))
      if (tree[i + 1]?.t !== 'text') into.appendChild(doc.createTextNode(GUARD))
    }
  })
}

export function render(root: HTMLElement, atoms: Atom[], chips: Chips) {
  const doc = root.ownerDocument
  const fragment = doc.createDocumentFragment()
  release(root)
  const drawn: Drawn = []
  build(doc, fragment, toTree(atoms), chips, drawn)
  pictures.set(root, drawn)
  // Without it a last empty line has no height and no place for the cursor.
  const end = doc.createElement('br')
  end.setAttribute('data-end', '')
  fragment.appendChild(end)
  root.replaceChildren(fragment)
}

function markOf(el: Element): Mark | null {
  const tag = el.getAttribute('data-m') ?? BROWSER[el.nodeName]
  if (!tag) return null
  return newMark(tag, { href: el.getAttribute('data-href') ?? undefined, lang: el.getAttribute('data-lang') ?? undefined })
}

export function read(root: Node): Atom[] {
  const atoms: Atom[] = []
  const walk = (node: Node, marks: Mark[]) => {
    node.childNodes.forEach((child) => {
      if (child.nodeType === 3) {
        for (const c of (child.textContent ?? '').split('')) if (c !== GUARD) atoms.push({ c, marks })
        return
      }
      if (child.nodeType !== 1) return
      const el = child as Element
      const key = el.getAttribute('data-key')
      const name = el.getAttribute('data-var') ?? key
      const custom = el.getAttribute('data-emoji')
      if (custom !== null) atoms.push({ chip: 'emoji', name: custom, alt: el.getAttribute('data-alt') ?? '', marks })
      else if (name !== null) atoms.push({ chip: key === null ? 'var' : 'key', name, marks })
      else if (el.nodeName === 'BR') {
        // The browser's own placeholder at the very end is not a line.
        if (!el.hasAttribute('data-end') && !(node === root && el === root.lastChild)) atoms.push({ c: '\n', marks })
      } else {
        if ((el.nodeName === 'DIV' || el.nodeName === 'P') && atoms.length > 0) atoms.push({ c: '\n', marks })
        const mark = markOf(el)
        walk(el, mark ? [...marks, mark] : marks)
      }
    })
  }
  walk(root, [])
  return atoms
}

/** Elements we did not make: the field is drawn again from what was read. */
export function foreign(root: HTMLElement): boolean {
  return root.querySelector('*:not([data-m]):not(.bt-chip):not(.bt-chip-emoji):not(.bt-chip-emoji *):not(br)') !== null || root.querySelector('br:not([data-end])') !== null
}

export function offsetOf(root: HTMLElement, node: Node, offset: number): number {
  const range = root.ownerDocument.createRange()
  range.setStart(root, 0)
  range.setEnd(node, offset)
  return read(range.cloneContents()).length
}

/** The DOM point of a position. */
export function pointAt(root: HTMLElement, position: number): [Node, number] {
  let seen = 0
  const find = (node: Node): [Node, number] | null => {
    for (const child of Array.from(node.childNodes)) {
      if (child.nodeType === 3) {
        const text = child.textContent ?? ''
        const length = text.split(GUARD).join('').length
        if (position <= seen + length) {
          let at = 0
          for (let left = position - seen; at < text.length && (left > 0 || text[at] === GUARD); at++) if (text[at] !== GUARD) left--
          return [child, at]
        }
        seen += length
      } else if (child instanceof HTMLElement && (child.dataset.var !== undefined || child.dataset.key !== undefined || child.dataset.emoji !== undefined)) seen++
      else if (child.nodeName !== 'BR') {
        const found = find(child)
        if (found) return found
      }
    }
    return null
  }
  return find(root) ?? [root, Math.max(0, root.childNodes.length - 1)]
}
