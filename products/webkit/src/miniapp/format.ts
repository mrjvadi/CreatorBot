// Numbers and dates for a mini app. Digits are always Latin; the calendar
// follows the language.

import { langMeta } from './langs'

export const num = (v: number, maxFraction = 0): string => v.toLocaleString('en-US', { maximumFractionDigits: maxFraction })

const GB = 1024 ** 3
const MB = 1024 ** 2

/** Bytes as a number and the unit key ("gb" or "mb"). */
export function sizeParts(bytes: number): { value: string; unit: 'gb' | 'mb' } {
  return bytes >= GB || bytes === 0 ? { value: num(bytes / GB, 1), unit: 'gb' } : { value: num(bytes / MB), unit: 'mb' }
}

function dateLocale(lang: string): string {
  const m = langMeta(lang)
  return `${m.locale}-u-nu-latn${m.calendar === 'persian' ? '-ca-persian' : ''}`
}

export function date(iso: string, lang: string): string {
  const d = new Date(iso)
  return isNaN(d.getTime()) ? '—' : new Intl.DateTimeFormat(dateLocale(lang), { day: 'numeric', month: 'long', year: 'numeric', numberingSystem: 'latn' }).format(d)
}

export function dateTime(iso: string, lang: string): string {
  const d = new Date(iso)
  return isNaN(d.getTime()) ? '—' : new Intl.DateTimeFormat(dateLocale(lang), { day: 'numeric', month: 'long', hour: '2-digit', minute: '2-digit', hour12: false, numberingSystem: 'latn' }).format(d)
}

/** Persian and Arabic digits a person typed, as Latin ones. */
export const latinDigits = (s: string): string => s.replace(/[۰-۹٠-٩]/g, (c) => String((c.charCodeAt(0) & 0xf) % 10))
