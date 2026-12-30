// Amounts travel in the minor unit of their currency.
import { toMajor, toMinor } from '../discount/money'
import { n } from '../lib'

type T = (key: string, params?: Record<string, string | number>) => string

const PLACES: Record<string, number> = { TON: 9, TRON: 6, TRX: 6, USD: 2 }
const UNITS: Record<string, string> = { IRT: 'toman', XTR: 'stars' }

export const places = (currency: string): number => PLACES[currency] ?? 0

/** «۱۲٬۰۰۰ تومان». */
export function amount(minor: number, currency: string, t: T): string {
  const p = places(currency)
  const unit = UNITS[currency]
  const figure = n(minor / 10 ** p, { maximumFractionDigits: p })
  return `${figure} ${unit ? t(unit) : currency}`
}

export const unitOf = (currency: string, t: T): string => (UNITS[currency] ? t(UNITS[currency]) : currency)

/** A typed amount as minor units; "" is 0 (no limit). */
export const parseAmount = (text: string, currency: string): number => toMinor(text, places(currency))
export const showAmount = (minor: number, currency: string): string => toMajor(minor, places(currency))
