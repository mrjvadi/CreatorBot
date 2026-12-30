// The agent serves the button editor (products/kit/bottext) and this one call.
import { createApi } from '@kit/api'

const CODES: Record<string, string> = {
  invalid: 'The value is not valid',
  internal: 'Something went wrong',
  not_found: 'Nothing found',
}

export const { call } = createApi({ codes: CODES })

export type Perms = Record<never, boolean>
export type Me = { telegram_id: number; owner: boolean; perms: Perms; instance: string; bot_username: string }
export const me = () => call<Me>('GET', 'api/me')
