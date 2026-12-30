// Reads canonical sources (a JSON list on stdin) and passes each through the
// visual editor: parse, atoms, elements, read back, serialise. The bundler and
// its modules come from a panel's node_modules; the elements are a stand-in
// with only what dom.ts uses.
//
//   node roundtrip.mjs < vectors.json
import path from 'node:path'
import { createRequire } from 'node:module'
import { readFileSync } from 'node:fs'

const here = import.meta.dirname
const esbuild = createRequire(path.resolve(here, '../../../guardian/web/x'))('esbuild')
const rich = path.resolve(here, '../../src/bottext/rich')
const built = await esbuild.build({
  stdin: { contents: "export * from './source'; export * from './model'; export * from './dom'", resolveDir: rich, loader: 'ts' },
  bundle: true, format: 'esm', write: false, logLevel: 'silent',
})
const m = await import('data:text/javascript;base64,' + Buffer.from(built.outputFiles[0].text).toString('base64'))

class Node {
  childNodes = []
  attributes = new Map()
  constructor(nodeType, nodeName, doc) { Object.assign(this, { nodeType, nodeName, ownerDocument: doc }) }
  appendChild(child) { this.childNodes.push(...(child.nodeType === 11 ? child.childNodes : [child])) }
  replaceChildren(child) { this.childNodes = []; this.appendChild(child) }
  setAttribute(k, v) { this.attributes.set(k, v) }
  getAttribute(k) { return this.attributes.get(k) ?? null }
  hasAttribute(k) { return this.attributes.has(k) }
  get lastChild() { return this.childNodes.at(-1) }
  get textContent() { return this.data ?? this.childNodes.map((c) => c.textContent).join('') }
  set textContent(v) { this.childNodes = []; this.appendChild(this.ownerDocument.createTextNode(v)) }
}
const doc = {
  createElement: (tag) => new Node(1, tag.toUpperCase(), doc),
  createTextNode: (data) => Object.assign(new Node(3, '#text', doc), { data }),
  createDocumentFragment: () => new Node(11, '#fragment', doc),
}

const chips = (_, name) => ({ label: name, required: false, unknown: false })
// Where nothing can be drawn the chip holds the plain emoji and keeps the id.
const all = (node) => node.childNodes.flatMap((c) => [c, ...all(c)])
{
  const source = 'a <tg-emoji emoji-id="5368324170671202286">🎉</tg-emoji> b'
  const root = doc.createElement('div')
  m.render(root, m.fromTree(m.parse(source)), chips)
  const chip = all(root).find((n) => n.getAttribute?.('data-emoji'))
  const back = m.serialize(m.toTree(m.read(root)))
  if (chip.textContent !== '🎉' || back !== source) {
    console.log('plain emoji:', JSON.stringify(chip.textContent), JSON.stringify(back))
    process.exit(1)
  }
}

const vectors = JSON.parse(readFileSync(0, 'utf8'))
let bad = 0
for (const source of vectors) {
  const tree = m.parse(source)
  const root = doc.createElement('div')
  if (tree) m.render(root, m.fromTree(tree), chips)
  const back = tree ? m.serialize(m.toTree(m.read(root))) : null
  if (back !== source && bad++ < 5) console.log('differs:', JSON.stringify(source), '->', JSON.stringify(back))
}
console.log(`${vectors.length - bad}/${vectors.length} sources round-trip`)
process.exit(bad ? 1 : 0)
