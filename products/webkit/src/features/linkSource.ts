export type Source = 'bot' | 'own'

/** The refusals of products/kit/joinlink, for a product's createApi codes. */
export const LINK_ERRORS: Record<string, string> = {
  bad_source: 'The value is not valid',
  link_required: 'Enter your link',
  bad_link: 'The link must be a Telegram join link starting with https://t.me/',
  other_chat: 'This link belongs to another channel',
  no_invite_right: 'Give the bot the right to invite users, or give your own link',
  telegram_link: 'Telegram did not make a link; the previous one is kept',
}
