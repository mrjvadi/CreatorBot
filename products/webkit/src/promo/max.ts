import { MAX_AD_BUTTONS } from './api'

/** The number a person typed, kept inside 0..MAX_AD_BUTTONS; anything unreadable is 0. */
export function clampMax(raw: string): number {
  const v = parseInt(raw, 10)
  if (Number.isNaN(v)) return 0
  return Math.max(0, Math.min(MAX_AD_BUTTONS, v))
}
