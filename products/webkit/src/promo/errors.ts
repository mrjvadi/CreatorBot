// What kit/link records as a link's last error for an ad bot, in words a
// person can act on. The result is an English dictionary sentence: pass it
// through t().

const WORDS: Record<string, string> = {
  no_answer: 'The ad bot did not answer. It may be stopped, or the connection is down.',
  bad_reply: 'The ad bot answered, but the answer could not be trusted. Connect it again from its panel.',
  rate_limited: 'This bot asks the ad bot too fast; it will slow down by itself.',
  bad_request: 'The ad bot did not understand the question.',
  unknown_op: 'The ad bot is an older version that cannot answer this.',
  internal: 'The ad bot had a problem answering.',
}

export function adLinkProblem(code: string | undefined): string {
  if (!code) return ''
  return WORDS[code] ?? 'Something is wrong with the connection to the ad bot.'
}
