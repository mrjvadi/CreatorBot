// How a product writes and reads amounts; amounts travel in minor units.

type T = (key: string, params?: Record<string, string | number>) => string

export type MoneyConfig = {
  /** «۱۲٬۰۰۰ تومان». */
  format: (minor: number, currency: string, t: T) => string
  /** Decimal places of a currency; 0 when the field takes whole units. */
  decimals: (currency: string) => number
  /** A fixed list to choose from; without it the currency is typed. */
  currencies?: string[]
  defaultCurrency: string
}

/** Persian and Arabic digits as Latin ones. */
export const latin = (s: string): string =>
  s.replace(/[۰-۹]/g, (d) => String('۰۱۲۳۴۵۶۷۸۹'.indexOf(d))).replace(/[٠-٩]/g, (d) => String('٠١٢٣٤٥٦٧٨٩'.indexOf(d)))

/** Whole digits only, for a count or a whole amount. */
export const digits = (s: string): string => latin(s).replace(/[^0-9]/g, '')

/** Minor units as a plain decimal: 1500000000 with 9 places is «1.5». */
export function toMajor(minor: number, places: number): string {
  if (minor === 0) return ''
  if (places === 0) return String(minor)
  const s = String(minor).padStart(places + 1, '0')
  const frac = s.slice(-places).replace(/0+$/, '')
  return s.slice(0, -places) + (frac ? '.' + frac : '')
}

/** A typed decimal as minor units, without floating point; extra places are cut. */
export function toMinor(text: string, places: number): number {
  const [whole = '', frac = ''] = latin(text).replace(/[٫]/g, '.').replace(/[^0-9.]/g, '').split('.')
  const n = Number(whole.slice(0, 13) + frac.slice(0, places).padEnd(places, '0'))
  return Number.isSafeInteger(n) ? n : 0
}
