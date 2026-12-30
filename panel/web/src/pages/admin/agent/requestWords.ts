import type { StandingRequest } from '../../../agentRequestsApi'

type T = (key: string, values?: Record<string, string>) => string

const STYLE_WORDS: Record<string, string> = {
  'length:short': 'answer briefly',
  'length:long': 'answer at length',
  'tone:friendly': 'in a friendly tone',
  'tone:formal': 'in a formal tone',
  'tone:witty': 'with wit',
  'tone:brief': 'to the point',
  'emoji:none': 'without emoji',
  'emoji:few': 'with a few emoji',
  'emoji:many': 'with plenty of emoji',
  'rich:true': 'with formatting',
  'rich:false': 'as plain text',
  'language:fa': 'in Persian',
  'language:en': 'in English',
}

function style(r: StandingRequest, t: T): string {
  const parts = Object.entries(r.fields).map(([k, v]) => STYLE_WORDS[`${k}:${v}`]).filter((w): w is string => !!w).map((w) => t(w))
  return [...parts, r.action].filter(Boolean).join(t(', '))
}

// describeRequest says one standing request in a sentence.
export function describeRequest(r: StandingRequest, t: T): string {
  const values = { when: r.trigger, what: r.action }
  switch (r.kind) {
    case 'call_me':
      return t('Call them “{what}”', values)
    case 'reply':
      return t(r.fields.direction ? 'When someone says “{when}”, answer like this: {what}' : 'When someone says “{when}”, reply “{what}”', values)
    case 'react':
      return t(r.fields.on === 'reply_to_me' ? 'When someone replies to it, react with {what}' : 'When someone says “{when}”, react with {what}', values)
    case 'style':
      return t('How to answer: {what}', { what: style(r, t) })
    default:
      return r.action
  }
}
