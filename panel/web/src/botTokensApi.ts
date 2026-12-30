import { call } from './api'

// The tokens of the platform's own bots (platformbots). A token only goes up.

export type TokenBot = 'wallet' | 'creator' | 'ads' | 'nil' | 'monitor'
export type TokenService = { name: string; username: string; running: boolean; applied: boolean; problem: '' | 'cannot_open' | 'rejected' | 'revoked'; seen_at: string | null }
export type BotToken = {
  bot: TokenBot
  saved: boolean
  bot_id: number
  username: string
  saved_at: string | null
  saved_by: number
  revision: number
  previous: { username: string; env: boolean; same_bot: boolean } | null
  services: TokenService[]
}
export type BotTokens = { ready: boolean; bots: BotToken[] }
export type TokenPreview = { bot_id: number; username: string; same_bot: boolean }

const base = '/api/admin/bot-tokens'

export const botTokens = {
  list: () => call<BotTokens>('GET', base),
  check: (bot: TokenBot, token: string) => call<TokenPreview>('POST', `${base}/${bot}/check`, { token }),
  save: (bot: TokenBot, token: string, confirm: string, revision: number) => call<BotTokens>('POST', `${base}/${bot}`, { token, confirm, revision }),
  back: (bot: TokenBot, confirm: string, revision: number) => call<BotTokens>('POST', `${base}/${bot}/back`, { confirm, revision }),
}
