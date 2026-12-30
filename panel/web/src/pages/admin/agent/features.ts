// Every switch the service may send, in the order shown. A switch it did not
// send belongs to a later version and is not shown.
export const FEATURES: [string, string, string][] = [
  ['web_search', 'Search the web', 'Web and news search.'],
  ['open_page', 'Open pages', 'Read the text of a web page.'],
  ['screenshot', 'Screenshots', 'Send a picture of a page.'],
  ['market_price', 'Market prices', 'Currency, gold and coin prices from the price service.'],
  ['memory', 'Memory', 'Remember what a person asks it to.'],
  ['reminders', 'Reminders', 'Remind a person at a chosen time.'],
  ['calculator', 'Calculator', 'Exact arithmetic.'],
  ['files', 'Files', 'Read text, CSV, Markdown and JSON files up to 1 MB.'],
  ['learn_profile', 'Learn about people', 'Learn a person’s interests from what they write to it.'],
  ['news', 'Personal news', 'News that follows the person’s topics.'],
  ['daily_brief', 'Daily brief', 'A short news message each day, for people who ask for it.'],
  ['knowledge', 'Knowledge bank', 'Keep checked answers and use them again.'],
  ['claim_check', 'Claim checking', 'Check whether a claim is true.'],
  ['weather', 'Weather', 'Current weather, forecast and air quality.'],
  ['translate', 'Translation', 'Translate text.'],
  ['dictionary', 'Dictionary', 'Meanings of words.'],
  ['movies', 'Movies', 'Film search and new releases.'],
  ['music', 'Music', 'Information about music.'],
  ['hafez', 'Hafez', 'A reading from Hafez.'],
  ['joke', 'Jokes', 'Tell a joke.'],
  ['price_chart', 'Price charts', 'Send a price chart as a picture.'],
  ['convert', 'Conversion', 'Convert currencies and units.'],
  ['calendar', 'Calendar', 'Jalali, Gregorian and Hijri dates and holidays.'],
  ['world_time', 'World time', 'The time in other places.'],
  ['random', 'Random', 'Dice, coin, choosing and teams.'],
  ['poll', 'Polls', 'Make a poll when a member asks.'],
  ['image', 'Images', 'Make pictures, when a provider is set.'],
  ['speech', 'Voice answers', 'Speak answers, when a provider is set.'],
  ['transcribe', 'Voice to text', 'Read voice messages, when a provider is set.'],
  ['fetch_file', 'Send files from links', 'Bring the file behind a link into the chat.'],
  ['file_link', 'Public file links', 'Give a public link for a file.'],
  ['rich_answers', 'Formatted answers', 'Headings, tables and folded parts in Telegram.'],
  ['requests', 'Standing requests', 'Remember and follow what people ask it to always do.'],
  ['group_requests', 'Group requests', 'Group admins may set requests for the whole group.'],
  ['reactions', 'Reactions', 'React with an emoji when a request asks for it.'],
  ['learned_answers', 'Answer from memory', 'What the model was asked once is answered without asking again.'],
  ['more_button', '“More” button', 'A short answer first; details behind the button.'],
  ['shared_answers', 'One answer for everybody', 'The same checked answer is given while it holds.'],
  ['refresh_button', '“Refresh” button', 'Under answers that change over time.'],
  ['followups', 'Follow-up question', 'One button for a next question; never in groups.'],
  ['premium_emoji', 'Nilteam emoji', 'Draws the custom emoji pack into messages.'],
  ['own_buttons', 'Your own buttons', 'Off: the buttons you added to the menus are not sent; the layout stays.'],
  ['management', 'Platform management', 'Only for the owner, in a private chat: status, errors, today’s numbers, finding a user, restarting a bot. Never money, tokens or admins. Works only if set up on the server.'],
]

// Some switches work only with another one on.
const NEEDS: Record<string, [string, string]> = {
  shared_answers: ['knowledge', 'Not in effect: the knowledge bank is off.'],
}

// The line to show instead of the help when a switch cannot take effect.
export function withoutEffect(key: string, on: (key: string) => boolean): string | null {
  const need = NEEDS[key]
  return need && !on(need[0]) ? need[1] : null
}

// The switches the service lets one group turn off.
export const GROUP_FEATURES = ['web_search', 'open_page', 'screenshot', 'calculator', 'files', 'market_price', 'news', 'knowledge', 'claim_check',
  'weather', 'translate', 'dictionary', 'movies', 'music', 'hafez', 'joke', 'price_chart', 'convert', 'calendar', 'world_time', 'random', 'poll',
  'image', 'speech', 'fetch_file', 'requests', 'group_requests', 'reactions', 'learned_answers',
  'more_button', 'shared_answers', 'refresh_button', 'followups', 'premium_emoji']
