// The editor's source as Telegram's text and entities, and back. Offsets are
// UTF-16 units, which is what a JavaScript string counts.

import { parse, serialize, type Tree } from './source'

export type TextEntity = { type: string; offset: number; length: number; url?: string; language?: string; custom_emoji_id?: string }

const TYPES: Record<string, string> = {
  b: 'bold', i: 'italic', u: 'underline', s: 'strikethrough', spoiler: 'spoiler', code: 'code', pre: 'pre', blockquote: 'blockquote', a: 'text_link',
}

/** A source that does not parse is taken as plain words. */
export function toEntities(source: string): { text: string; entities: TextEntity[] } {
  const entities: TextEntity[] = []
  let text = ''
  const walk = (tree: Tree) => {
    for (const node of tree) {
      if (node.t === 'text') text += node.text
      else if (node.t === 'emoji') {
        entities.push({ type: 'custom_emoji', offset: text.length, length: node.alt.length, custom_emoji_id: node.id })
        text += node.alt
      } else if (node.t !== 'el') text += node.t === 'var' ? `{${node.name}}` : `{{${node.name}}}`
      else {
        const offset = text.length
        walk(node.children)
        const type = TYPES[node.tag]
        if (type && text.length > offset) entities.push({ type, offset, length: text.length - offset, url: node.href, language: node.lang })
      }
    }
  }
  const tree = parse(source)
  if (tree) walk(tree)
  else text = source
  return { text, entities: entities.sort((a, b) => a.offset - b.offset || b.length - a.length) }
}

const TAGS = Object.fromEntries(Object.entries(TYPES).map(([tag, type]) => [type, tag]))
TAGS.expandable_blockquote = 'blockquote'

/**
 * The source that reads back as text with these entities. Entities the editor
 * does not write (a bare link, a mention) stay plain: Telegram finds them
 * again. Spans that cross each other are cut where the outer one ends.
 */
export function fromEntities(text: string, entities: TextEntity[]): string {
  const spans = entities
    .filter((e) => e.type === 'custom_emoji' || TAGS[e.type])
    .sort((a, b) => a.offset - b.offset || b.length - a.length)
  const build = (from: number, to: number, list: TextEntity[]): Tree => {
    const out: Tree = []
    let at = from
    for (let i = 0; i < list.length; ) {
      const e = list[i]!
      const start = Math.max(e.offset, at)
      const end = Math.min(e.offset + e.length, to)
      if (end <= start) {
        i++
        continue
      }
      if (start > at) out.push({ t: 'text', text: text.slice(at, start) })
      let j = i + 1
      while (j < list.length && list[j]!.offset < end) j++
      if (e.type === 'custom_emoji') out.push({ t: 'emoji', id: e.custom_emoji_id ?? '', alt: text.slice(start, end) })
      else out.push({ t: 'el', tag: TAGS[e.type]!, href: e.url, lang: e.language, children: build(start, end, list.slice(i + 1, j)) })
      at = end
      i = j
    }
    if (to > at) out.push({ t: 'text', text: text.slice(at, to) })
    return out
  }
  return serialize(build(0, text.length, spans))
}
