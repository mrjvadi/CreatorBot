// Language and calendar follow the language switch; display digits stay Latin.

import { currentLang, currentLocale, hasTranslation } from '../i18n'

export function when(iso: string | null | undefined): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (isNaN(d.getTime()) || d.getTime() === 0 || d.getFullYear() < 1971) return '—'
  return new Intl.DateTimeFormat(currentLocale, { dateStyle: 'medium', timeStyle: 'short', numberingSystem: 'latn' }).format(d)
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
  return v.toLocaleString(currentLocale, { ...opts, numberingSystem: 'latn' })
}

// faSafe keeps an untranslated, purely Latin server sentence from reaching a
// Persian screen: it returns `fallback` (a dictionary key) instead. A message
// with a Persian translation, or one that already contains Persian, passes.
export function faSafe(msg: string, fallback: string): string {
  if (currentLang !== 'fa' || !msg || hasTranslation(msg)) return msg
  if (/[\u0600-\u06FF]/.test(msg) || !/[A-Za-z]/.test(msg)) return msg
  return fallback
}

// reasonText shows a server-given reason (a restore problem, a Telegram
// refusal) in Persian, with a generic fallback; never the raw English code.
export function reasonText(raw: string, t: (k: string) => string, fallback = 'No reason given'): string {
  return t(faSafe(raw, fallback))
}

