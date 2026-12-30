// lane A: pieces shared by the customer pages (bots, bot, purchases, wallet,
// new bot, advertise): health and term chips, the error-to-sentence map, a
// list loader that can refresh quietly, and the filter chips.

import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { AlertTriangle, CheckCircle2, CircleDashed, Loader2, PauseCircle, type LucideIcon } from 'lucide-react'
import { api, ApiError, type Config, type Health, type Instance } from '../api'
import { useT } from '../i18n'
import { botLink, describe, n, useLoad, when, type Loaded } from '../lib'
import { StatusChip, useErrorText, type Tone } from '../ui'

const Spinner: LucideIcon = ((p: Record<string, unknown>) => <Loader2 {...p} className="spin" />) as unknown as LucideIcon

export function HealthChip({ health }: { health: Health }) {
  const { t } = useT()
  switch (health) {
    case 'healthy':
      return <StatusChip tone="ok" icon={CheckCircle2}>{t('Healthy')}</StatusChip>
    case 'starting':
      return <StatusChip tone="warn" icon={Spinner}>{t('Starting')}</StatusChip>
    case 'unhealthy':
      return <StatusChip tone="danger" icon={AlertTriangle}>{t('Unhealthy')}</StatusChip>
    case 'stopped':
      return <StatusChip tone="danger" icon={PauseCircle}>{t('Stopped')}</StatusChip>
    default:
      return <StatusChip tone="neutral" icon={CircleDashed}>{t('Unknown')}</StatusChip>
  }
}

// ── the paid term ──────────────────────────────────────────────────────────

export type Phase = 'none' | 'ok' | 'soon' | 'grace' | 'expired'
const DAY = 86_400_000

export function termOf(i: Instance, now = Date.now()): { phase: Phase; days: number } {
  const exp = new Date(i.expires_at).getTime()
  const grace = new Date(i.grace_until).getTime()
  if (!exp || isNaN(exp) || new Date(i.expires_at).getFullYear() < 1971) return { phase: 'none', days: 0 }
  const days = Math.ceil((exp - now) / DAY)
  if (now < exp) return { phase: days <= 7 ? 'soon' : 'ok', days }
  if (now < grace) return { phase: 'grace', days: 0 }
  return { phase: 'expired', days: 0 }
}

// termDays is not on the instance; it is derived from the subscription's
// last term so the sentence is right even after several renewals.
export function termDays(b: Instance): number {
  const created = new Date(b.created_at).getTime()
  const exp = new Date(b.expires_at).getTime()
  const days = Math.round((exp - created) / DAY / (b.renewals + 1))
  return days > 0 ? days : 30
}

// TermChip: «۵ روز مانده», «در مهلت تمدید», «تمام شده»; only when it needs attention.
export function TermLine({ b }: { b: Instance }) {
  const { t } = useT()
  const { phase, days } = termOf(b)
  if (phase === 'none') return <span className="muted">{t('No end date')}</span>
  if (phase === 'ok')
    return <span className="muted">{t(b.cancelled ? 'Ends {when}' : 'Renews {when}', { when: when(b.expires_at, 'relative') })}</span>
  if (phase === 'soon') return <StatusChip tone="warn">{t(b.cancelled ? '{n} days left' : '{n} days left — renew', { n: n(days) })}</StatusChip>
  if (phase === 'grace') return <StatusChip tone="orange">{t('Grace period until {when}', { when: when(b.grace_until, 'date') })}</StatusChip>
  return <StatusChip tone="danger">{t('Ended')}</StatusChip>
}

export function termTone(b: Instance): Tone {
  const p = termOf(b).phase
  return p === 'expired' ? 'danger' : p === 'grace' ? 'orange' : p === 'soon' ? 'warn' : 'neutral'
}

// ── errors ─────────────────────────────────────────────────────────────────

const REASONS: Record<string, string> = {
  insufficient_funds: 'Your balance is not enough.',
  bot_already_active: 'This Telegram bot is already running on the platform. Check My bots, or create a new bot in @BotFather.',
  purchase_in_flight: 'A purchase of this plan is already in progress. Wait for it to finish.',
  term_over: 'The paid term is over. Renew the bot instead.',
  not_renewable: 'This plan is not renewable.',
  bad_token: 'Telegram does not recognise this token',
  not_for_sale: 'This plan is not for sale right now.',
  key_reused: 'This request was already sent. Reload the page and try again.',
  invalid_input: 'Check what you wrote and try again.',
  busy: 'This is being handled right now. Try again in a moment.',
  not_active: 'This bot is not active.',
  already_decided: 'This request was already decided.',
  not_pending: 'This request was already decided.',
  not_cancellable: 'This can no longer be cancelled.',
  daily_cap_exceeded: 'The daily limit is reached. Try again tomorrow.',
  asset_disabled: 'This currency is not available right now.',
  hold_settled: 'This was already settled.',
  exists: 'This already exists.',
  in_use: 'This is in use right now.',
  caller_not_allowed: 'This part is not available right now. Try again in a moment.',
}

// useApiError turns a failed call into a sentence a person can use: the
// stable reason first, then the dictionary, never raw server text.
export function useApiError(): (e: unknown) => string {
  const { t } = useT()
  const text = useErrorText()
  return useCallback(
    (e) => {
      if (e instanceof ApiError) {
        const r = REASONS[e.reason]
        if (r) return t(r)
        if (e.code === 'unavailable' || e.status === 503) return t('This part is not available right now. Try again in a moment.')
      }
      return text(describe(e))
    },
    [t, text],
  )
}

// failureText: the sentence for a refused or failed purchase; the raw code
// stays out of sight (callers put it in a disclosure).
export function failureKey(failure: string | undefined): string {
  if (failure && /fund|balance|cover|insufficient/i.test(failure)) return 'Your balance is not enough.'
  return 'The purchase did not go through. Anything reserved is returned to your wallet.'
}

// ── loading that can refresh without flashing ──────────────────────────────

// useLive loads, keeps the data on screen while it reloads, and (optionally)
// polls while `again(data)` says so. `set` replaces the data directly.
export function useLive<T>(load: () => Promise<T>, deps: unknown[], again?: (d: T) => boolean, every = 4000): [Loaded<T>, () => void, (d: T) => void] {
  const [v, setV] = useState<Loaded<T>>({ state: 'loading' })
  const [tick, setTick] = useState(0)
  const keep = useRef(false)
  const vref = useRef(v)
  vref.current = v
  useEffect(() => {
    let live = true
    if (!(keep.current && vref.current.state === 'ok')) setV({ state: 'loading' })
    load().then(
      (data) => live && setV({ state: 'ok', data }),
      (e) => live && setV((p) => (keep.current && p.state === 'ok' ? p : { state: 'error', error: describe(e) })),
    )
    return () => {
      live = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick])
  useEffect(() => {
    if (v.state !== 'ok' || !again?.(v.data)) return
    const h = window.setTimeout(() => {
      keep.current = true
      setTick((x) => x + 1)
    }, every)
    return () => window.clearTimeout(h)
  }, [v, again, every])
  const reload = useCallback(() => {
    keep.current = true
    setTick((x) => x + 1)
  }, [])
  const set = useCallback((d: T) => setV({ state: 'ok', data: d }), [])
  return [v, reload, set]
}

// ── filter chips ───────────────────────────────────────────────────────────

export function FilterChips<K extends string>({ items, value, onChange, label }: { items: { id: K; label: ReactNode }[]; value: K; onChange: (k: K) => void; label: string }) {
  return (
    <div className="fchips" role="radiogroup" aria-label={label}>
      {items.map((it) => (
        <button key={it.id} type="button" role="radio" aria-checked={it.id === value} className="fchip" onClick={() => onChange(it.id)}>
          {it.label}
        </button>
      ))}
    </div>
  )
}

// plain amount for copying: Latin digits, dot decimal, no unit.
export function plainAmount(minor: number | string): string {
  const s = String(minor).padStart(10, '0')
  const whole = s.slice(0, -9).replace(/^0+(?=\d)/, '')
  const frac = s.slice(-9).replace(/0+$/, '')
  return frac ? `${whole}.${frac}` : whole
}

export function monthLabel(iso: string): string {
  return new Intl.DateTimeFormat(document.documentElement.lang === 'en' ? 'en-US' : 'fa-IR', { month: 'long', year: 'numeric' }).format(new Date(iso))
}

// ── notes and reasons written by the system or an operator ─────────────────

// Reasons the wallet, the chain watcher and the operator's presets write into
// a note. Each becomes a plain sentence; nothing raw reaches the customer.
const NOTES: [RegExp, string][] = [
  [/underpaid/i, 'The amount sent was less than the request, so nothing was credited.'],
  [/bounced/i, 'The transfer bounced and was returned to you.'],
  [/failed on chain|aborted/i, 'The transfer failed on the network.'],
  [/no text comment|no memo|no comment/i, 'The transfer had no comment, so we could not match it.'],
  [/no top-up has the memo|unknown memo|wrong asset/i, 'We could not match the transfer to a request.'],
  [/overpaid/i, 'Only the requested amount was credited.'],
]
const NOTE_FALLBACK = 'The request was not accepted. If you already paid, contact support.'

// useNoteText: the sentence for a rejection note. A known code maps to a
// sentence; text an operator wrote is shown only when it is in the reader's
// own script (Persian in fa); anything else gets the generic sentence.
export function useNoteText(): (note: string | undefined | null) => string {
  const { t, lang } = useT()
  return useCallback(
    (note) => {
      const s = (note ?? '').trim()
      if (!s) return t(NOTE_FALLBACK)
      for (const [re, key] of NOTES) if (re.test(s)) return t(key)
      if (/^(ton|tx|ton tx)\b[:\s]/i.test(s) || /[=_]{1}/.test(s)) return t(NOTE_FALLBACK)
      const persian = /[\u0600-\u06FF]/.test(s)
      if (lang === 'fa' ? persian : !persian) return s
      return t(NOTE_FALLBACK)
    },
    [t, lang],
  )
}

// useBotLinks: where the three bots live (from /api/config). Each link is ''
// when the bot's username is not configured, and the caller then shows none.
export function useBotLinks(): { wallet: (start?: string) => string; creator: (start?: string) => string; ads: (start?: string) => string } {
  const [cfg] = useLoad<Config>(() => api.config(), [])
  const c = cfg.state === 'ok' ? cfg.data : null
  return {
    wallet: (s = '') => botLink(c?.wallet_bot_username, s),
    creator: (s = '') => botLink(c?.creator_bot_username, s),
    ads: (s = '') => botLink(c?.ads_bot_username, s),
  }
}
