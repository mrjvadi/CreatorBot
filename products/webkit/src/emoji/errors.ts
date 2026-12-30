// The server's refusals of the emoji calls, so no product has to list them.

import { ApiError } from '../api'
import { describe } from '../lib/load'

const CODES: Record<string, string> = {
  emoji_not_found: 'This emoji or set was not found.',
  bad_link: 'This link is not an emoji set link.',
  not_emoji_set: 'This set is not a set of custom emoji.',
  library_full: 'The library is full; remove some first.',
  too_many: 'Too many requests; wait a moment.',
}

export const emojiError = (e: unknown): string => (e instanceof ApiError && CODES[e.code]) || describe(e)
