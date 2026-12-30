// Screenshots of the harness: node shoot.mjs <outDir> [namePrefix]
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const OUT = process.argv[2] ?? 'shots'
const ONLY = process.argv[3] ?? ''
const BASE = process.env.HARNESS ?? 'http://localhost:5972'
const DEBUG = 9431
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
const click = (selector, text = '') => `[...document.querySelectorAll('${selector}')].find(e=>e.textContent.includes('${text}')).click()`
const later = (a, b) => `${a};setTimeout(()=>{${b}},600)`
const type = (selector, value) => `{const e=document.querySelector('${selector}');Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(e,'${value}');e.dispatchEvent(new Event('input',{bubbles:true}))}`
const scroll = (selector) => `document.querySelector('${selector}').scrollIntoView()`

// name, route, query, script after load, viewport only (a dialog)
const PAGES = [
  ['methods', '/payment-methods'],
  ['methods-empty', '/payment-methods', 'scenario=empty'],
  ['methods-loading', '/payment-methods', 'scenario=slow'],
  ['methods-error', '/payment-methods', 'scenario=error'],
  ['methods-view-only', '/payment-methods', 'perms=view'],
  ['methods-none', '/payment-methods', 'perms=none'],
  ['method-card', '/payment-methods/card'],
  ['method-card-key', '/payment-methods/card', '', later(click('button', 'ساخت کلید تازه'), scroll('.pay-group')), true],
  ['method-card-invalid', '/payment-methods/card', '', type('.pay-pair input', '9000000') + ';' + later(click('button', 'ذخیرهٔ تنظیمات'), scroll('.pay-pair')), true],
  ['method-card-dialog', '/payment-methods/card', '', later(click('button', 'افزودن کارت'), type('dialog[open] input', '1234') + ';' + click('dialog[open] button', 'ذخیره')), true],
  ['method-card-view-only', '/payment-methods/card', 'perms=view'],
  ['method-zarinpal', '/payment-methods/zarinpal', '', click('button', 'تست اتصال')],
  ['method-nextpay', '/payment-methods/nextpay'],
  ['payments', '/payments'],
  ['payments-empty', '/payments', 'scenario=empty'],
  ['payments-error', '/payments', 'scenario=error'],
  ['payment-held', '/payments', '', click('.pay-item', 'K7MQ4D'), true],
  ['payment-receipt', '/payments', '', click('.pay-item', 'R2XH9B'), true],
  ['payment-confirm', '/payments', '', later(click('.pay-item', 'R2XH9B'), click('.pay-actions button', 'تأیید')), true],
  ['payment-view-only', '/payments', 'perms=view', click('.pay-item', 'R2XH9B'), true],
  ['deposits', '/deposits'],
  ['deposits-empty', '/deposits', 'scenario=empty'],
  ['deposit-attach', '/deposits', '', click('.pay-deposit button'), true],
  ['methods-en', '/payment-methods', 'lang=en'],
  ['payments-en', '/payments', 'lang=en'],
]
const VIEWS = { m: { width: 390, height: 844, deviceScaleFactor: 1, mobile: true }, d: { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false } }

const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'payshoot-'))
const chrome = spawn('google-chrome', ['--headless=new', '--disable-gpu', '--hide-scrollbars', '--disable-background-timer-throttling', '--disable-renderer-backgrounding', `--remote-debugging-port=${DEBUG}`, `--user-data-dir=${profile}`, 'about:blank'], { stdio: 'ignore' })
let ws
for (let i = 0; i < 80 && !ws; i++) {
  try {
    const page = (await (await fetch(`http://127.0.0.1:${DEBUG}/json`)).json()).find((t) => t.type === 'page')
    if (page) ws = new WebSocket(page.webSocketDebuggerUrl)
  } catch {
    /* chrome is still starting */
  }
  await sleep(250)
}
if (ws.readyState !== WebSocket.OPEN) await new Promise((r) => (ws.onopen = r))
let id = 0
const pending = new Map()
const problems = []
ws.onmessage = (e) => {
  const m = JSON.parse(e.data)
  if (m.method === 'Runtime.exceptionThrown') problems.push(m.params.exceptionDetails.exception?.description)
  if (m.method === 'Runtime.consoleAPICalled' && m.params.type !== 'log' && m.params.type !== 'debug' && m.params.type !== 'info') problems.push(m.params.args.map((a) => a.value).join(' '))
  pending.get(m.id)?.(m)
  pending.delete(m.id)
}
// A call Chrome never answers is reported and skipped, so one hang does not stop the run.
const send = (method, params = {}) =>
  new Promise((ok) => {
    const mine = ++id
    const timer = setTimeout(() => {
      problems.push(`${method} got no answer`)
      console.log('no answer', method)
      ok({})
    }, 25000)
    pending.set(mine, (m) => {
      clearTimeout(timer)
      ok(m)
    })
    ws.send(JSON.stringify({ id: mine, method, params }))
  })
const ev = async (expression) => (await send('Runtime.evaluate', { expression, returnByValue: true })).result?.result?.value

// The dev server compiles on demand: wait until the page has drawn.
async function ready() {
  for (let i = 0; i < 120; i++) {
    await sleep(250)
    if (await ev(`!!document.querySelector('.page-head, main .notice, main .skeleton')`)) break
  }
  await sleep(700)
}

fs.mkdirSync(OUT, { recursive: true })
await send('Page.enable')
await send('Runtime.enable')
await send('Page.bringToFront')
for (const [name, route, query = '', script, fixed] of PAGES) {
  if (!name.startsWith(ONLY)) continue
  for (const theme of ['light', 'dark']) {
    for (const [v, view] of Object.entries(VIEWS)) {
      await send('Emulation.setDeviceMetricsOverride', view)
      await send('Page.navigate', { url: 'about:blank' })
      const q = query.includes('lang=') ? query : `lang=fa&${query}`
      await send('Page.navigate', { url: `${BASE}/?theme=${theme}&${q}#${route}` })
      await ready()
      if (script) {
        await ev(script)
        await sleep(1200)
      }
      const width = await ev('document.documentElement.scrollWidth')
      if (width > view.width) problems.push(`${name} ${v}: scrolls sideways (${width})`)
      if (!fixed) await send('Emulation.setDeviceMetricsOverride', { ...view, height: Math.min(4000, Math.max(view.height, await ev('document.documentElement.scrollHeight'))) })
      await sleep(250)
      const shot = await send('Page.captureScreenshot', { format: 'png' })
      if (shot.result) fs.writeFileSync(`${OUT}/${name}-${theme}-${v}.png`, Buffer.from(shot.result.data, 'base64'))
      console.log(name, theme, v)
    }
  }
}
console.log(problems.length ? [...new Set(problems)].join('\n') : 'no console errors, no sideways scroll')
ws.close()
chrome.kill()
process.exit(0)
