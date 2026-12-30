// The engine answers a refusal with English detail (400) or its own sentence
// (409); the panel says what to do about it in the reader's language.
import { ApiError } from '../api'
import { describe } from '../lib'

type T = (key: string, params?: Record<string, string | number>) => string

const INVALID: [RegExp, string][] = [
  [/card number is wrong/, 'This card number is not right. Check the 16 digits.'],
  [/card is already there/, 'This card is already in the list.'],
  [/at most \d+ cards/, 'There is no room for another card (20 at most).'],
  [/card that was shown keeps its number/, 'A card that customers have seen keeps its number. Switch it off and add the new one.'],
  [/deposit is smaller/, 'The deposit is less than the price of this payment.'],
  [/minimum and maximum/, 'The smallest amount is larger than the largest one.'],
  [/auto approve/, 'Automatic approval can wait 7 days at most.'],
  [/minimum account age/, 'The account age is not right.'],
  [/label or note/, 'The name or the note is too long.'],
]

export type Context = 'settings' | 'payment' | 'deposit'

export function payError(e: unknown, t: T, context: Context): string {
  if (!(e instanceof ApiError)) return t(describe(e))
  const raw = e.code
  if (e.status === 400) {
    const known = INVALID.find(([re]) => re.test(raw))
    if (known) return t(known[1])
    const detail = raw.replace(/^payments: invalid:\s*/, '')
    return detail && detail !== raw ? t('The settings were not accepted: {detail}', { detail }) : t('Something in the form is not right. Check it.')
  }
  if (e.status === 409 && context === 'settings') return t('These settings were changed somewhere else. Reload the page and try again.')
  if (e.status === 409 && raw) return raw
  if (e.status === 404 && context === 'deposit') return t('No payment has this tracking code.')
  return t(describe(e))
}
