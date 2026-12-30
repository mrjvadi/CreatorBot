import { formatScaled, NANO_DIGITS } from '../../../aiUnits'
import { n } from '../../../lib'

// usd shows nano-USD in the page's digits; display only.
export const usd = (nano: number): string => n(Number(formatScaled(nano, NANO_DIGITS)), { maximumFractionDigits: 6 })
