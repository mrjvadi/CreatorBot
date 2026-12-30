import { ApiError } from '../../../api'
import { useT } from '../../../i18n'
import { describe } from '../../../lib'
import { useErrorText } from '../../../ui'
import type { TokenBot, TokenService } from '../../../botTokensApi'

export const BOT_ORDER: TokenBot[] = ['wallet', 'creator', 'ads', 'nil', 'monitor']

export const BOT_NAMES: Record<TokenBot, string> = {
  wallet: 'Wallet bot',
  creator: 'Creator bot',
  ads: 'Ads bot',
  nil: 'Nil assistant',
  monitor: 'Monitoring bot',
}

export const SERVICE_NAMES: Record<TokenService['name'], string> = {
  walletbot: 'Wallet bot itself',
  creatorbot: 'Creator bot itself',
  adsbot: 'Ads bot itself',
  nilagent: 'The assistant itself',
  monitor: 'The monitoring service',
  creator: 'Creator service notices',
  panel: 'Panel login',
  ads: 'Ads service notices',
}

// A @username that keeps its order inside right-to-left text.
export const handle = (username: string) => `\u2066@${username}\u2069`

// What moving to another bot changes, for every bot and for each one.
const ALWAYS = [
  'People must press Start on the new bot. Until then it cannot message them.',
  'Links already sent or shared stay on the old bot. New links use the new @username.',
  'Add the new bot again to every group and channel the old one is in.',
  'Files and pictures the old bot received may not open with the new one.',
]

const PER_BOT: Record<TokenBot, string[]> = {
  wallet: ['Top-up notices do not arrive before Start.'],
  creator: [
    'Before saving, send /setdomain for the new bot in BotFather with this panel’s address, or the login button will not work.',
    'Panel login goes through the new bot. A login that was already started fails once; sign in again.',
    'Expiry and upgrade notices do not arrive before Start.',
  ],
  ads: ['Campaign decision notices do not arrive before Start.'],
  nil: ['Conversations and reminders start again with the new bot.'],
  monitor: ['The owner must press Start on it, or alerts do not arrive.'],
}

export const consequences = (bot: TokenBot) => [...PER_BOT[bot], ...ALWAYS]

const REASONS: Record<string, string> = {
  no_key: 'The platform bots service has no token key, so nothing can be saved.',
  bad_token: 'That is not a bot token.',
  rejected: 'Telegram refused this token.',
  telegram_unavailable: 'Telegram did not answer. Try again.',
  webhook_set: 'This bot has a webhook set. Delete the webhook first.',
  used_by_platform_bot: 'This bot is already used by another platform bot.',
  used_by_pool: 'This bot is in the member-bot pool.',
  pool_unavailable: 'The member service did not answer, so nothing was saved.',
  already_current: 'This token is already the current one.',
  confirm_needed: 'Type the new @username exactly to confirm.',
  changed: 'Someone else changed this bot meanwhile. Look again, then retry.',
  no_previous: 'There is no previous token to go back to.',
  no_env_token: 'This bot has no token in the server settings, so there is nothing there to go back to. Save another token instead.',
}

export function useProblem() {
  const { t } = useT()
  const text = useErrorText()
  return (e: unknown) => {
    if (e instanceof ApiError && REASONS[e.reason]) return t(REASONS[e.reason]!)
    return text(describe(e))
  }
}
