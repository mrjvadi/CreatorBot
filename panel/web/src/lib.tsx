// Small shared pieces: hash routing, async loading, and a few controls.
//
// Routing is by hash ("#/codes/abc") on purpose: the app is served from one
// index.html under a prefix the hub chooses, and a hash route never asks the
// server for anything, so no server-side fallback and no knowledge of the
// prefix are needed on either side.

import { useCallback, useEffect, useState, type CSSProperties, type ReactNode } from 'react'
import { api, ApiError } from './api'
import { currentLocale } from './i18n'

// ── routing ────────────────────────────────────────────────────────────────

export function useRoute(): string {
  const read = () => {
    const h = window.location.hash.replace(/^#/, '')
    // a query ("/wallet?return=/new") is not part of the route
    return h.startsWith('/') ? (h.split('?')[0] ?? '/') : '/'
  }
  const [route, setRoute] = useState(read)
  useEffect(() => {
    const on = () => setRoute(read())
    window.addEventListener('hashchange', on)
    return () => window.removeEventListener('hashchange', on)
  }, [])
  return route
}

export function navigate(to: string) {
  window.location.hash = to
}

export function Link({ to, className, style, children, current, title, onClick }: { to: string; className?: string; style?: CSSProperties; children: ReactNode; current?: boolean; title?: string; onClick?: () => void }) {
  return (
    <a href={'#' + to} className={className} style={style} aria-current={current ? 'page' : undefined} title={title} onClick={onClick}>
      {children}
    </a>
  )
}

// ── async ──────────────────────────────────────────────────────────────────

export type Loaded<T> = { state: 'loading' } | { state: 'error'; error: string } | { state: 'ok'; data: T }

export function useLoad<T>(load: () => Promise<T>, deps: unknown[]): [Loaded<T>, () => void, (d: T) => void] {
  const [v, setV] = useState<Loaded<T>>({ state: 'loading' })
  const [tick, setTick] = useState(0)
  useEffect(() => {
    let live = true
    setV({ state: 'loading' })
    load().then(
      (data) => live && setV({ state: 'ok', data }),
      (e) => live && setV({ state: 'error', error: describe(e) }),
    )
    return () => {
      live = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick])
  const reload = useCallback(() => setTick((t) => t + 1), [])
  const set = useCallback((data: T) => setV({ state: 'ok', data }), [])
  return [v, reload, set]
}

// The new-bot wizard keeps its choices (never the bot token) here while the
// customer visits the wallet; logging out forgets them.
export const NEWBOT_DRAFT = 'panel.newbot.draft'

export async function logout() {
  try {
    sessionStorage.removeItem(NEWBOT_DRAFT)
  } catch {
    /* private mode */
  }
  try {
    await api.logout()
  } finally {
    window.location.replace('/login')
  }
}

// describe turns an error into a sentence; the result is a dictionary key
// (or a server message), so pass it through t().
export function describe(e: unknown): string {
  if (e instanceof ApiError) return e.message
  if (e instanceof TypeError) return 'Could not reach the server'
  return e instanceof Error ? e.message : String(e)
}

// ── formatting ─────────────────────────────────────────────────────────────
// Locale follows the language switch (i18n.currentLocale). In Persian,
// amounts and prose use Persian digits and the unit comes AFTER the number
// («۴ TON»). Technical values (ids, tokens, domains, versions) stay Latin and
// are shown in Mono by the components that render them.

export type DateStyle = 'date' | 'datetime' | 'relative' | 'smart'

function validDate(iso: string | null | undefined): Date | null {
  if (!iso) return null
  const d = new Date(iso)
  if (isNaN(d.getTime()) || d.getTime() === 0 || d.getFullYear() < 1971) return null
  return d
}

function relative(d: Date): string {
  const diff = d.getTime() - Date.now()
  const abs = Math.abs(diff)
  const rtf = new Intl.RelativeTimeFormat(currentLocale, { numeric: 'auto' })
  const units: [Intl.RelativeTimeFormatUnit, number][] = [
    ['year', 31_536_000_000],
    ['month', 2_592_000_000],
    ['day', 86_400_000],
    ['hour', 3_600_000],
    ['minute', 60_000],
  ]
  for (const [u, ms] of units) if (abs >= ms) return rtf.format(Math.round(diff / ms), u)
  return rtf.format(0, 'minute')
}

// when formats an instant. 'datetime' (default, as before) prints date and
// time; 'date' only the date; 'relative' «۳ روز دیگر»; 'smart' is relative
// within a week of now and a plain date otherwise. Pair 'relative'/'smart'
// with the full date in a title (see DateText).
export function when(iso: string | null | undefined, style: DateStyle = 'datetime'): string {
  const d = validDate(iso)
  if (!d) return '—'
  if (style === 'relative') return relative(d)
  if (style === 'smart' && Math.abs(d.getTime() - Date.now()) < 7 * 86_400_000) return relative(d)
  if (style === 'date' || style === 'smart') return new Intl.DateTimeFormat(currentLocale, { dateStyle: 'medium' }).format(d)
  return new Intl.DateTimeFormat(currentLocale, { dateStyle: 'medium', timeStyle: 'short' }).format(d)
}

export function whenFull(iso: string | null | undefined): string {
  return when(iso, 'datetime')
}

// toLocalInput renders an ISO instant for <input type="datetime-local">,
// which wants local wall time with no zone.
export function toLocalInput(iso: string | null): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export function fromLocalInput(v: string): string | null {
  if (!v) return null
  const d = new Date(v)
  return isNaN(d.getTime()) ? null : d.toISOString()
}

export function n(v: number, opts?: Intl.NumberFormatOptions): string {
  return v.toLocaleString(currentLocale, opts)
}

const NBSP = '\u00a0'
const MAX_DECIMALS = 4

// amount renders a minor-unit amount as a number only: every asset on this
// platform carries 9 decimals (TON's nanoton, and CREDIT matches it), so the
// integer is split, not divided, and nothing is lost to floating point. At
// most 4 decimals are shown, trailing zeros are dropped, and a non-zero
// amount below the 4th decimal shows as «<۰٫۰۰۰۱».
export function amount(minor: number | string): string {
  const raw = String(minor)
  const neg = raw.startsWith('-')
  const s = raw.replace(/^-/, '')
  const whole = s.length > 9 ? s.slice(0, -9) : '0'
  const fracAll = s.padStart(10, '0').slice(-9)
  const frac = fracAll.slice(0, MAX_DECIMALS).replace(/0+$/, '')
  const nonZero = /[1-9]/.test(s)
  const w = Number(whole).toLocaleString(currentLocale)
  const dec = new Intl.NumberFormat(currentLocale).formatToParts(0.5).find((p) => p.type === 'decimal')?.value ?? '.'
  if (!frac && Number(whole) === 0 && nonZero) return '<' + toLocaleDigits('0') + dec + toLocaleDigits('0001')
  return (neg ? '\u2212' : '') + w + (frac ? dec + toLocaleDigits(frac) : '')
}

// exactAmount renders a minor-unit amount as the plain decimal a wallet app
// takes: ASCII digits, a dot, all nine decimals significant, trailing zeros
// dropped. Unlike amount() it never rounds; it is what an operator pastes.
export function exactAmount(minor: number | string): string {
  const s = String(minor).replace(/^-/, '').replace(/\D/g, '').padStart(10, '0')
  const whole = s.slice(0, -9).replace(/^0+(?=\d)/, '')
  const frac = s.slice(-9).replace(/0+$/, '')
  return (String(minor).startsWith('-') ? '-' : '') + whole + (frac ? '.' + frac : '')
}

// money = amount + unit, the unit AFTER the number, joined by a no-break
// space so a line break never separates them. Use <MoneyText> in JSX (unit
// muted, bidi-isolated); this string form is for places that need text.
export function money(minor: number | string, asset: string): string {
  return '\u2066' + amount(minor) + NBSP + asset + '\u2069' // LRI..PDI: the pair reads «۴ TON» even inside RTL text
}

// moneyPlain is the same without the bidi marks, for aria-labels and titles.
export function moneyPlain(minor: number | string, asset: string): string {
  return amount(minor) + NBSP + asset
}

function toLocaleDigits(s: string): string {
  return s.replace(/\d/g, (d) => Number(d).toLocaleString(currentLocale))
}

// writeClipboard copies text; falls back to execCommand on http pages and
// old browsers that have no async clipboard.
export async function writeClipboard(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.setAttribute('readonly', '')
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    let ok = false
    try {
      ok = document.execCommand('copy')
    } catch {
      ok = false
    }
    ta.remove()
    return ok
  }
}

// shortRef: a long reference (a transaction hash) as «0xA9f3…4d5e»; short
// ones are left alone. The full value belongs in a title and a copy button.
export function shortRef(v: string, head = 6, tail = 4): string {
  return v.length <= head + tail + 3 ? v : v.slice(0, head) + '…' + v.slice(-tail)
}

// useMedia tracks a CSS media query (one DataTable render at a time).
export function useMedia(query: string): boolean {
  const [m, setM] = useState(() => window.matchMedia(query).matches)
  useEffect(() => {
    const mq = window.matchMedia(query)
    const on = () => setM(mq.matches)
    on()
    mq.addEventListener('change', on)
    return () => mq.removeEventListener('change', on)
  }, [query])
  return m
}

// toMinor parses what a person typed ("2.5") into minor units, refusing
// anything that is not a plain positive decimal with at most 9 places.
export function toMinor(input: string): number | null {
  const v = input.trim().replace(/[٠-٩۰-۹]/g, (d) => String('٠١٢٣٤٥٦٧٨٩'.indexOf(d) >= 0 ? '٠١٢٣٤٥٦٧٨٩'.indexOf(d) : '۰۱۲۳۴۵۶۷۸۹'.indexOf(d))).replace('٫', '.').replace(',', '')
  if (!/^\d+(\.\d{1,9})?$/.test(v)) return null
  const [w, f = ''] = v.split('.')
  const minor = Number(w) * 1_000_000_000 + Number((f + '000000000').slice(0, 9))
  return minor > 0 && Number.isSafeInteger(minor) ? minor : null
}

// botLink: https://t.me/<username>[?start=<payload>]. An empty or missing
// username gives '' so the caller shows no link at all.
export function botLink(username: string | undefined | null, start = ''): string {
  const u = (username ?? '').replace(/^@/, '').trim()
  if (!/^[A-Za-z0-9_]{4,32}$/.test(u)) return ''
  return 'https://t.me/' + u + (/^[A-Za-z0-9_-]{1,64}$/.test(start) ? '?start=' + start : '')
}

// botStart: the creator bot's deep-link payload for one instance. The bot
// reads «bot_<public id>» (the uuid the panel shows) and, for older links,
// «bot_<rest>» which opens «inst:<rest>»; any other id has no deep link.
export function botStart(instanceId: string): string {
  if (/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(instanceId)) return 'bot_' + instanceId
  return instanceId.startsWith('inst:') && instanceId.length > 5 ? 'bot_' + instanceId.slice(5) : ''
}
