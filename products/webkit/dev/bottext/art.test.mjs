// The one drawing of a custom emoji (src/emoji/art.ts) on a stand-in DOM: what
// it shows for each kind and when a picture cannot be had. The bundler comes
// from a panel's node_modules, as in roundtrip.mjs.
//
//   node --test art.test.mjs
import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import path from 'node:path'
import { test } from 'node:test'

const here = import.meta.dirname
const esbuild = createRequire(path.resolve(here, '../../../guardian/web/x'))('esbuild')
const built = await esbuild.build({
  stdin: { contents: "export * from './art'; export * from './player'", resolveDir: path.resolve(here, '../../src/emoji'), loader: 'ts' },
  bundle: true, format: 'esm', write: false, logLevel: 'silent',
})
const m = await import('data:text/javascript;base64,' + Buffer.from(built.outputFiles[0].text).toString('base64'))

// Which files the server has: a path that is missing answers with an error.
const files = new Set()
const asked = []
const kinds = { 1: 'static', 2: 'animated', 3: 'video' }

class Element {
  children = []
  listeners = {}
  className = ''
  textContent = ''
  classList = {
    add: (c) => (this.className += ` ${c}`),
    remove: (c) => (this.className = this.className.split(' ').filter((x) => x !== c).join(' ')),
  }
  constructor(tag) { Object.assign(this, { tag, ownerDocument: doc }) }
  appendChild(c) { this.children.push(c); c.parent = this }
  replaceChildren(c) { this.children = []; this.appendChild(c) }
  remove() { if (this.parent) this.parent.children = this.parent.children.filter((c) => c !== this) }
  addEventListener(type, fn) { this.listeners[type] = fn }
  pause() {}
  set src(url) {
    this.url = url
    asked.push(url)
    // A moment later, as a browser would answer.
    setTimeout(() => this.listeners[files.has(url) ? (this.tag === 'video' ? 'loadeddata' : 'load') : 'error']?.(), 1)
  }
}
const doc = { createElement: (tag) => new Element(tag) }

let reduced = false
globalThis.matchMedia = () => ({ get matches() { return reduced }, addEventListener() {}, removeEventListener() {} })
globalThis.IntersectionObserver = class {
  constructor(tell) { this.tell = tell }
  observe() { this.tell([{ isIntersecting: true }]) }
  disconnect() {}
}
globalThis.fetch = async (url) => {
  asked.push(url)
  if (url.startsWith('api/emoji/kinds')) {
    const ids = decodeURIComponent(url.split('ids=')[1]).split(',')
    const items = ids.filter((id) => kinds[id[0]]).map((id) => ({ id, alt: '🎉', kind: kinds[id[0]] }))
    return { ok: true, json: async () => ({ items }) }
  }
  return { ok: files.has(url), text: async () => '{"v":"5"}' }
}

const settle = () => new Promise((r) => setTimeout(r, 60))
const shown = (host) => host.children.map((c) => (c.tag === 'span' && c.className === 'em-alt' ? `alt:${c.textContent}` : `${c.tag}:${c.url ?? c.className.trim()}`))

async function draw(id, has = [], art = {}) {
  has.forEach((f) => files.add(f))
  const host = new Element('span')
  const stop = m.mountEmoji(host, { id, ...art })
  const first = shown(host)
  await settle()
  return { host, stop, first, now: shown(host) }
}

let played = []
let destroyed = 0
m.registerTgsPlayer(async () => ({
  loadAnimation: (o) => {
    played.push(o.autoplay)
    return { destroy: () => destroyed++ }
  },
}))

test('while loading it is the plain emoji; a static one becomes its picture', async () => {
  const got = await draw('100', ['api/emoji/file/100?thumb=1'])
  assert.deepEqual(got.first, ['alt:▫️'])
  assert.deepEqual(got.now, ['img:api/emoji/file/100?thumb=1'])
})

test('a video moves, without asking for a thumbnail', async () => {
  const got = await draw('300', ['api/emoji/file/300'])
  assert.deepEqual(got.now, ['video:api/emoji/file/300'])
  assert.ok(!asked.includes('api/emoji/file/300?thumb=1'))
  got.stop()
})

test('a TGS moves, and its player is taken down with it', async () => {
  played = []
  const got = await draw('200', ['api/emoji/file/200'])
  assert.deepEqual(got.now, ['span:em-lottie'])
  assert.deepEqual(played, [true])
  const before = destroyed
  got.stop()
  assert.equal(destroyed, before + 1)
})

test('less motion: the thumbnail, and without one the first frame held still', async () => {
  reduced = true
  played = []
  assert.deepEqual((await draw('201', ['api/emoji/file/201?thumb=1'])).now, ['img:api/emoji/file/201?thumb=1'])
  assert.deepEqual((await draw('202', ['api/emoji/file/202'])).now, ['span:em-lottie'])
  assert.deepEqual(played, [false])
  assert.deepEqual((await draw('302', ['api/emoji/file/302'])).now, ['video:api/emoji/file/302'])
  reduced = false
})

test('a moving one that will not load falls back to the thumbnail, then the plain emoji', async () => {
  assert.deepEqual((await draw('301', ['api/emoji/file/301?thumb=1'])).now, ['img:api/emoji/file/301?thumb=1'])
  assert.deepEqual((await draw('303')).now, ['alt:🎉'])
  assert.deepEqual((await draw('203')).now, ['alt:🎉'])
  assert.deepEqual((await draw('101')).now, ['alt:🎉'])
})

test('an unknown id keeps the plain emoji it came with and fetches no file', async () => {
  const got = await draw('999', [], { alt: '🔥' })
  assert.deepEqual(got.now, ['alt:🔥'])
  assert.ok(!asked.some((u) => u.startsWith('api/emoji/file/999')))
})

test('ids drawn together are asked in one request, and only once', async () => {
  const before = asked.filter((u) => u.startsWith('api/emoji/kinds')).length
  await Promise.all([draw('110'), draw('111'), draw('110')])
  await draw('110')
  assert.equal(asked.filter((u) => u.startsWith('api/emoji/kinds')).length, before + 1)
})
