import type { Place, Places } from './api'

/** What to say where the emoji is about to be used, as a dictionary key; '' when nothing is worth saying. */
export function placeNote(place: Place, places: Places): string {
  if (place === 'channel') {
    if (places.channels === 'yes') return ''
    return places.channels === 'no'
      ? 'This bot cannot send premium emoji to channels (that needs a username bought on Fragment); the channel sees the plain emoji.'
      : 'In channels premium emoji work only for a bot with a username bought on Fragment; otherwise the plain emoji is shown.'
  }
  if (places.groups === 'yes') return ''
  return places.groups === 'no'
    ? "This bot cannot send premium emoji here (its owner's account has no Telegram Premium); people see the plain emoji."
    : "Premium emoji show only if the bot's owner has Telegram Premium; otherwise people see the plain emoji."
}
