// What kit/link records as a link's last error, in words a person can act on.
// The key is an English dictionary sentence; callers pass it through t().

const WORDS: Record<string, string> = {
  no_answer: 'The member bot did not answer. It may be stopped, or the connection is down.',
  bad_reply: 'The member bot answered, but the answer could not be trusted. Connect it again from its panel.',
  rate_limited: 'This bot asks the member bot too fast; it will slow down by itself.',
  bad_request: 'The member bot did not understand the question.',
  unknown_op: 'The member bot is an older version that cannot answer this.',
  internal: 'The member bot had a problem answering.',
}

export function linkProblem(code: string | undefined): string {
  if (!code) return ''
  return WORDS[code] ?? 'Something is wrong with the connection to the member bot.'
}
