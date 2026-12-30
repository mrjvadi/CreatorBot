// This product's API client. Shapes mirror the Go side (internal/web).
import { createApi } from '@kit/api'

export { ApiError } from '@kit/api'

// Server error codes → English sentences (dictionary keys, translated in i18n/app.ts).
const CODES: Record<string, string> = {
  not_found: 'Not found',
  invalid: 'The value is not valid',
  forbidden: 'You do not have permission for this',
  internal: 'Something went wrong',
}

export const { call } = createApi({ codes: CODES })

export type Perms = { stats: boolean }
export type Me = { telegram_id: number; owner: boolean; perms: Perms; instance: string; bot_username: string }

export const api = {
  me: () => call<Me>('GET', 'api/me'),
}
