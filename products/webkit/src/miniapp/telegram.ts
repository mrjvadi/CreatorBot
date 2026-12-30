// The part of Telegram's Web App bridge a mini app needs, written from the
// public event protocol (core.telegram.org/api/web-events) so no script is
// fetched from telegram.org, which many users cannot reach. Every feature is
// asked of the client's Bot API version first; outside Telegram all calls do
// nothing.

export type ThemeParams = Partial<Record<string, string>>
export type InvoiceStatus = 'paid' | 'cancelled' | 'failed' | 'pending'

type Handler = (data: unknown) => void

interface NativeWindow {
  TelegramWebviewProxy?: { postEvent: (type: string, data: string) => void }
  external?: { notify?: (msg: string) => void }
  Telegram?: { WebView?: { receiveEvent: (type: string, data: unknown) => void } }
  TelegramGameProxy?: { receiveEvent: (type: string, data: unknown) => void }
  TelegramGameProxy_receiveEvent?: (type: string, data: unknown) => void
}

const win = window as unknown as NativeWindow

const launch = new URLSearchParams(window.location.hash.replace(/^#/, ''))

/** The signed launch data, '' outside Telegram. */
export const initData = launch.get('tgWebAppData') ?? ''
export const version = launch.get('tgWebAppVersion') ?? '6.0'
export const platform = launch.get('tgWebAppPlatform') ?? ''

/** The language Telegram says the person uses; only for the screens before the server answers. */
export function launchLanguage(): string {
  try {
    const user: unknown = JSON.parse(new URLSearchParams(initData).get('user') ?? '{}')
    return user && typeof user === 'object' && 'language_code' in user ? String(user.language_code) : ''
  } catch {
    return ''
  }
}

export function supports(min: string): boolean {
  const [a = 0, b = 0] = version.split('.').map(Number)
  const [c = 0, d = 0] = min.split('.').map(Number)
  return a > c || (a === c && b >= d)
}

const handlers = new Map<string, Set<Handler>>()

export function on(event: string, handler: Handler): () => void {
  const set = handlers.get(event) ?? new Set<Handler>()
  set.add(handler)
  handlers.set(event, set)
  return () => void set.delete(handler)
}

function receive(event: string, data: unknown) {
  handlers.get(event)?.forEach((h) => h(data))
}

const WEB_ORIGIN = 'https://web.telegram.org'
const framed = window.parent !== window

export function post(type: string, data: unknown = {}) {
  if (!initData) return
  if (win.TelegramWebviewProxy) win.TelegramWebviewProxy.postEvent(type, JSON.stringify(data))
  else if (win.external?.notify) win.external.notify(JSON.stringify({ eventType: type, eventData: data }))
  else if (framed) window.parent.postMessage(JSON.stringify({ eventType: type, eventData: data }), WEB_ORIGIN)
}

function listen() {
  win.Telegram = { WebView: { receiveEvent: receive } }
  win.TelegramGameProxy = { receiveEvent: receive }
  win.TelegramGameProxy_receiveEvent = receive
  window.addEventListener('message', (e) => {
    if (e.source !== window.parent || e.origin !== WEB_ORIGIN) return
    try {
      const msg = JSON.parse(String(e.data)) as { eventType?: string; eventData?: unknown }
      if (msg.eventType) receive(msg.eventType, msg.eventData)
    } catch {
      /* not ours */
    }
  })
}

/** Tells Telegram the page is drawn and takes the whole height. */
export function start() {
  listen()
  post('iframe_ready', { reload_supported: true })
  post('web_app_ready')
  post('web_app_expand')
  if (supports('7.7')) post('web_app_setup_swipe_behavior', { allow_vertical_swipe: false })
  if (supports('8.0')) {
    post('web_app_request_safe_area')
    post('web_app_request_content_safe_area')
  }
  for (const [event, prefix] of [['safe_area_changed', '--tg-safe'], ['content_safe_area_changed', '--tg-content-safe']] as const) {
    on(event, (d) => {
      if (!d || typeof d !== 'object') return
      for (const [side, px] of Object.entries(d)) if (typeof px === 'number') document.documentElement.style.setProperty(`${prefix}-${side}`, `${px}px`)
    })
  }
}

export const canShowBackButton = () => initData !== '' && supports('6.1')

export function setBackButton(visible: boolean) {
  if (canShowBackButton()) post('web_app_setup_back_button', { is_visible: visible })
}

export type Haptic = 'success' | 'error' | 'warning' | 'tap' | 'select'

export function haptic(kind: Haptic) {
  if (!supports('6.1')) return
  if (kind === 'tap') post('web_app_trigger_haptic_feedback', { type: 'impact', impact_style: 'light' })
  else if (kind === 'select') post('web_app_trigger_haptic_feedback', { type: 'selection_change' })
  else post('web_app_trigger_haptic_feedback', { type: 'notification', notification_type: kind })
}

const TME = /^https:\/\/(?:t|telegram)\.me\//i

/** Opens a web address: a t.me one inside Telegram, any other in the browser. Nothing but http(s) is opened. */
export function openLink(url: string) {
  if (!/^https?:\/\//i.test(url)) return
  if (initData && TME.test(url) && supports('6.1')) {
    const u = new URL(url)
    post('web_app_open_tg_link', { path_full: u.pathname + u.search })
  } else if (initData) post('web_app_open_link', { url })
  else window.open(url, '_blank', 'noopener,noreferrer')
}

/** Shows Telegram's Stars invoice and waits for how it ended. An old client gets the link instead. */
export function openInvoice(url: string): Promise<InvoiceStatus> {
  const slug = /^https:\/\/(?:t|telegram)\.me\/(?:\$|invoice\/)([\w=-]+)$/i.exec(url)?.[1]
  if (!slug || !supports('6.1') || !initData) {
    openLink(url)
    return Promise.resolve('pending')
  }
  return new Promise((resolve) => {
    const off = on('invoice_closed', (d) => {
      const closed = d as { slug?: string; status?: InvoiceStatus }
      if (closed.slug !== slug) return
      off()
      resolve(closed.status ?? 'pending')
    })
    post('web_app_open_invoice', { slug })
  })
}

export function themeParams(): ThemeParams {
  try {
    return JSON.parse(launch.get('tgWebAppThemeParams') ?? '{}') as ThemeParams
  } catch {
    return {}
  }
}
