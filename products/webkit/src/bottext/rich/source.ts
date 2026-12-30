// The stored form of a text, read and written the way products/kit/bottext
// does it, so the visual editor can show it. The server stays the only judge
// of what is allowed; this file only has to agree with it on canonical text
// (a test compares the two).

export type Element = { t: 'el'; tag: string; href?: string; lang?: string; children: Tree }
export type Leaf = { t: 'text'; text: string } | { t: 'var' | 'key'; name: string } | { t: 'emoji'; id: string; alt: string }
export type Tree = (Element | Leaf)[]

const TAGS: Record<string, string> = {
  b: 'b', strong: 'b', i: 'i', em: 'i', u: 'u', ins: 'u', s: 's', strike: 's', del: 's',
  'tg-spoiler': 'spoiler', span: 'spoiler', code: 'code', pre: 'pre', blockquote: 'blockquote', a: 'a',
}
const NAMED: Record<string, string> = { lt: '<', gt: '>', amp: '&', quot: '"' }

/** The character reference at the start of s, as [character, length]. */
function entity(s: string): [string, number] | null {
  const m = /^&(lt|gt|amp|quot|#[0-9]+|#[xX][0-9a-fA-F]+);/.exec(s.slice(0, 10))
  if (!m) return null
  const name = m[1] ?? ''
  if (!name.startsWith('#')) return [NAMED[name] ?? '', m[0].length]
  const code = /^#[xX]/.test(name) ? parseInt(name.slice(2), 16) : parseInt(name.slice(1), 10)
  if (code > 0x10ffff || (code >= 0xd800 && code <= 0xdfff)) return null
  return [String.fromCodePoint(code), m[0].length]
}

function unescape(s: string): string {
  let out = ''
  for (let i = 0; i < s.length; ) {
    const e = s[i] === '&' ? entity(s.slice(i)) : null
    out += e ? e[0] : s[i]
    i += e ? e[1] : 1
  }
  return out
}

/** `{name}` or `{{service.key}}` at the start of s. */
export function placeholder(s: string): { leaf: Leaf; size: number } | null {
  const key = /^\{\{([a-z0-9_-]{1,32}(?:\.[a-z0-9_-]{1,32}){0,2})\}\}/.exec(s)
  if (key) return { leaf: { t: 'key', name: key[1] ?? '' }, size: key[0].length }
  const v = /^\{([A-Za-z_][A-Za-z0-9_]{0,64})\}/.exec(s)
  return v ? { leaf: { t: 'var', name: v[1] ?? '' }, size: v[0].length } : null
}

/** A whole custom emoji at the start of s: one leaf, as the server reads it. */
export function emojiTag(s: string): { leaf: Leaf; size: number } | null {
  const m = /^<tg-emoji emoji-id="([1-9][0-9]{0,19})">([^<>"&]{1,40})<\/tg-emoji>/.exec(s)
  return m ? { leaf: { t: 'emoji', id: m[1] ?? '', alt: m[2] ?? '' }, size: m[0].length } : null
}

type Tag = { tag: string; written: string; closing: boolean; href?: string; lang?: string; size: number }

function attribute(t: Tag, attr: string): boolean {
  const quoted = (name: string) => new RegExp(`^${name}=("[^"]*"|'[^']*')$`).exec(attr)?.[1]?.slice(1, -1)
  if (t.written === 'a') {
    const v = quoted('href')
    t.href = v === undefined ? undefined : unescape(v)
    return t.href !== undefined
  }
  if (t.written === 'span') return quoted('class') === 'tg-spoiler'
  if (t.written === 'code' && attr) {
    t.lang = /^language-([a-z0-9+#-]{1,32})$/.exec(quoted('class') ?? '')?.[1]
    return t.lang !== undefined
  }
  return attr === ''
}

function readTag(s: string): Tag | null {
  const m = /^<(\/?)([^<>]*)>/.exec(s)
  if (!m) return null
  const closing = m[1] === '/'
  const body = m[2] ?? ''
  const cut = body.search(/[ \n\t]/)
  const written = (cut < 0 ? body : body.slice(0, cut)).toLowerCase()
  const attr = cut < 0 ? '' : body.slice(cut).trim()
  const tag = Object.hasOwn(TAGS, written) ? TAGS[written] : undefined
  if (!tag || (closing && attr)) return null
  const t: Tag = { tag, written, closing, size: m[0].length }
  return closing || attribute(t, attr) ? t : null
}

/** The tree of a source, or null when a tag is not closed or not open. */
export function parse(source: string): Tree | null {
  const root: Element = { t: 'el', tag: '', children: [] }
  const stack: { node: Element; written: string }[] = [{ node: root, written: '' }]
  const top = () => stack[stack.length - 1]!.node.children
  const text = (s: string) => {
    const last = top()[top().length - 1]
    if (last?.t === 'text') last.text += s
    else if (s) top().push({ t: 'text', text: s })
  }
  for (let i = 0; i < source.length; ) {
    const rest = source.slice(i)
    const tag = rest[0] === '<' ? readTag(rest) : null
    const value = rest[0] === '{' ? placeholder(rest) : rest[0] === '<' ? emojiTag(rest) : null
    const ref = rest[0] === '&' ? entity(rest) : null
    // Up to the next character that could start a token.
    let size = rest.slice(1).search(/[<{&]/) + 1 || rest.length
    if (tag?.closing) {
      const open = stack.pop()
      if (!open || stack.length === 0 || open.written !== tag.written) return null
      if (open.node.children.length === 0) top().pop()
    } else if (tag) {
      const node: Element = { t: 'el', tag: tag.tag, href: tag.href, lang: tag.lang, children: [] }
      top().push(node)
      stack.push({ node, written: tag.written })
    } else if (value) top().push(value.leaf)
    else text(ref ? ref[0] : rest.slice(0, size))
    size = tag?.size ?? value?.size ?? ref?.[1] ?? size
    i += size
  }
  return stack.length === 1 ? merged(root.children) : null
}

/** Joins literals that meet where an empty element was dropped. */
function merged(tree: Tree): Tree {
  const out: Tree = []
  for (const node of tree) {
    const last = out[out.length - 1]
    if (node.t === 'text' && last?.t === 'text') last.text += node.text
    else out.push(node.t === 'el' ? { ...node, children: merged(node.children) } : node)
  }
  return out
}

/** Only what would be read as a tag, reference or placeholder is escaped, in one pass. */
function literal(s: string): string {
  return s.replace(/<(?=[A-Za-z/])|&(?=[A-Za-z#])|\{(?=[A-Za-z0-9_{.-]|$)/g, (c) => (c === '<' ? '&lt;' : c === '&' ? '&amp;' : '&#123;'))
}

const escapeAttr = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')

function tags(e: Element): [string, string] {
  if (e.tag === 'spoiler') return ['<tg-spoiler>', '</tg-spoiler>']
  if (e.tag === 'a') return [`<a href="${escapeAttr(e.href ?? '')}">`, '</a>']
  if (e.tag === 'code' && e.lang) return [`<code class="language-${e.lang}">`, '</code>']
  return [`<${e.tag}>`, `</${e.tag}>`]
}

export function serialize(tree: Tree): string {
  return tree
    .map((node) => {
      if (node.t === 'text') return literal(node.text)
      if (node.t === 'emoji') return `<tg-emoji emoji-id="${node.id}">${node.alt}</tg-emoji>`
      if (node.t !== 'el') return node.t === 'var' ? `{${node.name}}` : `{{${node.name}}}`
      const [open, close] = tags(node)
      return open + serialize(node.children) + close
    })
    .join('')
}
