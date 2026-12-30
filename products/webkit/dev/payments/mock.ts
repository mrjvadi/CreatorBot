// A stand-in for payhttp.Admin (products/kit/payments/API.md) with made-up
// Persian data, kept in memory.
import type { IncomingMessage, ServerResponse } from 'node:http'
import { cards, deposits, detail, kinds, methods, payments } from './data'

type Res = ServerResponse
const json = (res: Res, body: unknown, status = 200) => {
  res.statusCode = status
  res.setHeader('Content-Type', 'application/json')
  res.end(JSON.stringify(body))
}
const read = (req: IncomingMessage) =>
  new Promise<any>((done) => {
    let text = ''
    req.on('data', (c) => (text += c))
    req.on('end', () => done(text ? JSON.parse(text) : {}))
  })

const receipt = `<svg xmlns="http://www.w3.org/2000/svg" width="360" height="460" direction="rtl" font-family="sans-serif"><rect width="360" height="460" fill="#f4f7fb"/><rect x="20" y="20" width="320" height="420" rx="14" fill="#fff" stroke="#ccd6e4"/><text x="180" y="70" text-anchor="middle" font-size="20" fill="#0c1a30">انتقال وجه موفق</text><text x="180" y="140" text-anchor="middle" font-size="30" fill="#0f6b3a">۱٬۲۵۰٬۴۷۳ ریال</text><text x="180" y="210" text-anchor="middle" font-size="16" fill="#526279">به کارت ۶۰۳۷ **** **** ۷۸۹۳</text><text x="180" y="245" text-anchor="middle" font-size="16" fill="#526279">۱۴۰۵/۱۰/۰۶ - ۱۴:۲۲</text></svg>`

async function handle(req: IncomingMessage, res: Res) {
  const url = new URL(req.url ?? '/', 'http://x')
  const path = url.pathname.replace(/^\/api\/pay/, '')
  const scenario = url.searchParams.get('scenario')
  if (url.pathname.startsWith('/api/receipt/')) {
    res.setHeader('Content-Type', 'image/svg+xml')
    return res.end(receipt)
  }
  if (url.pathname === '/api/lang') return json(res, { lang: 'fa', allowed: ['fa', 'en'], languages: [] })
  if (scenario === 'slow') return
  if (scenario === 'error') return json(res, { error: 'internal', code: 'internal' }, 500)
  const empty = scenario === 'empty'
  const get = req.method === 'GET'
  if (get && path === '/methods')
    return json(res, { methods: empty ? [] : methods, kinds, cards: empty ? [] : cards, switches: { pay_online: true, pay_sms: true, pay_auto_approve: false }, public_url: 'https://shop.example.ir' })
  if (get && /^\/methods\/\w+\/access$/.test(path))
    return json(res, { access: empty ? [] : [{ user_id: 5123456789, mode: 'block', note: 'رسید جعلی فرستاد', by: 111, at: '2026-12-20T10:00:00Z' }] })
  if (get && path === '/payments') {
    const q = url.searchParams
    const states: Record<string, string[]> = { review: ['review'], held: ['held'], paid: ['paid', 'refunded'], failed: ['failed', 'rejected'], waiting: ['open'] }
    let list = empty || q.get('before') ? [] : payments
    const tab = q.get('tab')
    if (tab) list = list.filter((p) => states[tab]?.includes(p.state))
    if (q.get('kind')) list = list.filter((p) => p.kind === q.get('kind'))
    if (q.get('code')) list = list.filter((p) => p.code === q.get('code')!.toUpperCase())
    if (q.get('user_id')) list = list.filter((p) => String(p.user_id) === q.get('user_id'))
    return json(res, { payments: list })
  }
  const one = path.match(/^\/payments\/(\d+)(?:\/(\w+))?$/)
  if (one) {
    const p = payments.find((x) => x.id === Number(one[1]))!
    if (one[2] === 'approve') p.state = 'paid'
    if (one[2] === 'reject') p.state = 'rejected'
    return json(res, detail(p))
  }
  if (get && path === '/deposits') {
    const s = url.searchParams.get('status')
    return json(res, { deposits: empty || url.searchParams.get('before') ? [] : deposits.filter((d) => !s || d.status === s) })
  }
  if (path.endsWith('/attach')) {
    const body = await read(req)
    const p = payments.find((x) => x.code === String(body.code).toUpperCase())
    return p ? json(res, detail(p)) : json(res, { error: 'not found', code: 'not_found' }, 404)
  }
  if (req.method === 'PUT' && /^\/methods\/\w+$/.test(path)) {
    const kind = path.split('/')[2]!
    const body = await read(req)
    let m = methods.find((x) => x.kind === kind)
    if (!m) methods.push((m = { ...methods[0]!, kind, label: '', secrets_set: [], values: {}, version: 0, problem: '', webhook_url: '', deposit_url: '' }))
    Object.assign(m, { enabled: body.enabled, ready: body.enabled, reason: body.enabled ? '' : 'pay.not_ready.off', reason_text: '', version: m.version + 1 })
    return json(res, m)
  }
  if (path.endsWith('/test')) return json(res, { supported: true, ok: false, message: 'کد پذیرنده پیدا نشد' })
  if (path === '/cards' && req.method === 'POST') return json(res, { error: 'payments: invalid: this card is already there', code: 'invalid' }, 400)
  return json(res, { ok: true, id: 1, deleted: false })
}

export function mockApi() {
  return {
    name: 'mock-pay-api',
    configureServer(server: { middlewares: { use: (fn: (req: IncomingMessage, res: Res, next: () => void) => void) => void } }) {
      server.middlewares.use((req, res, next) => (req.url?.startsWith('/api/') ? void handle(req, res) : next()))
    },
  }
}
