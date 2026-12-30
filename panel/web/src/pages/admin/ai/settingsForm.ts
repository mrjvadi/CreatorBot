import type { AISettings } from '../../../aiApi'
import { AT_COST_BP, bpToPercent, formatScaled, NANO_DIGITS, parseScaled, percentToBp } from '../../../aiUnits'

export type SettingsForm = { enabled: boolean; markup: string; rate: string; minutes: string; ceiling: string; rpm: string }
export type SettingsErrors = Partial<Record<keyof SettingsForm, string>>

// Bounds of the contract (platform-contracts/ai/v1).
const MAX_MARKUP_BP = 1_000_000
const MAX_MINUTES = 7 * 24 * 60
const MAX_RPM = 6000

export const toForm = (s: AISettings): SettingsForm => ({
  enabled: s.enabled,
  markup: bpToPercent(s.markup_bp),
  rate: s.rate_nano_usd_per_ton ? formatScaled(s.rate_nano_usd_per_ton, NANO_DIGITS) : '',
  minutes: String(Math.floor(s.rate_ttl_seconds / 60)),
  ceiling: formatScaled(s.platform_day_ceiling_nano_usd, NANO_DIGITS),
  rpm: String(s.requests_per_minute),
})

const within = (v: number | null, min: number, max: number): v is number => v !== null && v >= min && v <= max

// readForm is the settings to save, or what is wrong with each field (keys of
// the dictionary).
export function readForm(f: SettingsForm): { settings: AISettings } | { errors: SettingsErrors } {
  const markup = percentToBp(f.markup)
  const rate = f.rate.trim() === '' ? 0 : parseScaled(f.rate, NANO_DIGITS)
  const minutes = parseScaled(f.minutes, 0)
  const ceiling = parseScaled(f.ceiling, NANO_DIGITS)
  const rpm = parseScaled(f.rpm, 0)
  const errors: SettingsErrors = {}
  if (!within(markup, AT_COST_BP, MAX_MARKUP_BP)) errors.markup = 'Enter a percentage from 0 to 9900, with at most two decimals.'
  if (rate === null) errors.rate = 'Enter the price of one TON in dollars.'
  if (!within(minutes, 1, MAX_MINUTES)) errors.minutes = 'Enter whole minutes, from 1 to 10080.'
  if (ceiling === null) errors.ceiling = 'Enter an amount in dollars.'
  if (!within(rpm, 1, MAX_RPM)) errors.rpm = 'Enter a number from 1 to 6000.'
  if (Object.keys(errors).length) return { errors }
  return {
    settings: {
      enabled: f.enabled,
      markup_bp: markup!,
      rate_nano_usd_per_ton: rate!,
      rate_ttl_seconds: minutes! * 60,
      platform_day_ceiling_nano_usd: ceiling!,
      requests_per_minute: rpm!,
    },
  }
}
