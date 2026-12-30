// The demo chat: which messages are on the phone and what a press does. It
// only moves between declared screens; nothing leaves the browser.

import type { ScreenItem, ScreenKey, View } from './api'

export type Message = { id: number; from: 'user'; text: string } | { id: number; from: 'bot'; screen: string; trail: string[] }
export type Chat = { messages: Message[]; keyboard: string | null; past: Omit<Chat, 'past'>[]; next: number }

export const BACK = '@back'

export const emptyChat: Chat = { messages: [], keyboard: null, past: [], next: 1 }

export function screenOf(view: View, id: string): ScreenItem | undefined {
  return view.screens.find((s) => s.id === id)
}

/** The screen that shows a text, so picking it in the list opens it. */
export function screenForText(view: View, text: string): ScreenItem | undefined {
  return view.screens.find((s) => s.text === text)
}

function remember(c: Chat): Chat['past'] {
  return [...c.past.slice(-30), { messages: c.messages, keyboard: c.keyboard, next: c.next }]
}

/** Sends `said` as the user and lets the bot answer with a screen. */
export function say(view: View, c: Chat, said: string, screen: string): Chat {
  const messages: Message[] = [
    ...c.messages,
    { id: c.next, from: 'user', text: said },
    { id: c.next + 1, from: 'bot', screen, trail: [] },
  ]
  const keyboard = screenOf(view, screen)?.reply ? screen : c.keyboard
  return { messages: messages.slice(-30), keyboard, past: remember(c), next: c.next + 2 }
}

export function start(view: View): Chat {
  return say(view, emptyChat, '/start', view.start)
}

export function goBack(c: Chat): Chat {
  const last = c.past[c.past.length - 1]
  return last ? { ...last, past: c.past.slice(0, -1) } : c
}

/**
 * A press on a button under message `id`: like most bots, the message itself
 * turns into the next screen.
 */
export function press(view: View, c: Chat, id: number, key: ScreenKey): Chat {
  const at = c.messages.findIndex((m) => m.id === id)
  const msg = c.messages[at]
  if (!msg || msg.from !== 'bot') return c
  const to = key.to === BACK ? msg.trail[msg.trail.length - 1] : key.to
  if (!to) return key.to === BACK ? goBack(c) : c
  const trail = key.to === BACK ? msg.trail.slice(0, -1) : [...msg.trail, msg.screen]
  if (screenOf(view, to)?.reply) return { ...c, messages: [...c.messages, { id: c.next, from: 'bot', screen: to, trail: [] }], keyboard: to, past: remember(c), next: c.next + 1 }
  const messages = c.messages.map((m, i) => (i === at ? { ...msg, screen: to, trail } : m))
  return { ...c, messages, past: remember(c) }
}
