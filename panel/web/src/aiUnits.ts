// Exact conversions between what an operator types and what is saved: nano-USD,
// nano-TON (1 = 1e9) and basis points (10000 = at cost). Text is handled digit
// by digit, so nothing passes through floating point. No imports: it is checked
// by scripts/check-ai-units.mjs.

export const NANO_DIGITS = 9

// asciiDigits accepts Persian and Arabic digits and decimal marks.
export function asciiDigits(s: string): string {
  return s
    .replace(/[۰-۹]/g, (d) => String(d.charCodeAt(0) - 0x06f0))
    .replace(/[٠-٩]/g, (d) => String(d.charCodeAt(0) - 0x0660))
    .replace(/٫/g, '.')
    .replace(/[٬,\s]/g, '')
}

// parseScaled reads a non-negative decimal as an integer scaled by 10^digits.
// null: not a number, more decimals than can be kept, or too large to be exact.
export function parseScaled(input: string, digits: number): number | null {
  const m = /^(\d*)(?:\.(\d*))?$/.exec(asciiDigits(input))
  if (!m) return null
  const whole = m[1] ?? ''
  const frac = (m[2] ?? '').replace(/0+$/, '')
  if (!whole && !m[2]) return null
  if (frac.length > digits) return null
  const v = Number(whole + frac.padEnd(digits, '0'))
  return Number.isSafeInteger(v) ? v : null
}

// formatScaled is the reverse, without trailing zeros.
export function formatScaled(value: number, digits: number): string {
  const s = String(Math.trunc(Math.abs(value))).padStart(digits + 1, '0')
  const whole = s.slice(0, s.length - digits)
  const frac = s.slice(s.length - digits).replace(/0+$/, '')
  return (value < 0 ? '-' : '') + whole + (frac ? '.' + frac : '')
}

export const AT_COST_BP = 10_000
const PERCENT_DIGITS = 2 // 1% is 100 basis points

export function percentToBp(input: string): number | null {
  const extra = parseScaled(input, PERCENT_DIGITS)
  return extra === null ? null : AT_COST_BP + extra
}

export const bpToPercent = (bp: number): string => formatScaled(Math.max(0, bp - AT_COST_BP), PERCENT_DIGITS)

export type RateState = 'missing' | 'stale' | 'soon' | 'fresh'

// rateState: "soon" is the last quarter of the rate's life.
export function rateState(rate: number, setUnix: number, ttlSeconds: number, nowUnix: number): RateState {
  if (rate <= 0 || setUnix <= 0) return 'missing'
  const left = setUnix + ttlSeconds - nowUnix
  if (left <= 0) return 'stale'
  return left * 4 <= ttlSeconds ? 'soon' : 'fresh'
}
