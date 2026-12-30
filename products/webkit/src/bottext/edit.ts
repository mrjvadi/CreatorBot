// Pure editing logic: drafts, the toolbar's insertions and the wording of the
// server's refusals.

import { ApiError } from '../api'
import type { Change, Edit, Problem, View } from './api'
import { LAYOUT, savedKeyboard } from './keyboard/keys'
import { layoutString } from './keyboard/layout'

export type Drafts = Record<string, Edit>
/** `screen` says on which keyboard a button was picked; `key` is '~id' for an own one. */
export type Selection = { kind: 'text' | 'button'; key: string; screen?: string }

/** What is stored for a key right now. */
export function saved(view: View, key: string): Edit {
  if (key.startsWith('~')) return { value: savedKeyboard(view, key), hidden: false }
  const text = view.texts.find((t) => t.key === key)
  if (text) return { value: text.value, hidden: false }
  const button = view.buttons.find((b) => b.key === key)
  return { value: button?.value ?? null, hidden: button?.hidden ?? false }
}

export function declared(view: View, key: string): string {
  if (key.startsWith(LAYOUT)) {
    const screen = view.screens.find((s) => s.id === key.slice(LAYOUT.length))
    return screen ? layoutString(screen.default) : ''
  }
  return view.texts.find((t) => t.key === key)?.default ?? view.buttons.find((b) => b.key === key)?.default ?? ''
}

/** The text a selection belongs to: a button is edited under its message. */
export function textOf(view: View, s: Selection): string {
  if (s.kind === 'text') return s.key
  const has = (id: string) => view.screens.find((x) => x.id === id)
  const screen = (s.screen && has(s.screen)) || view.screens.find((x) => x.layout.rows.flat().includes(s.key) || x.rows.flat().some((k) => k.key === s.key))
  return screen?.text ?? ''
}

/** The drafts with one key changed; a draft equal to what is stored is dropped. */
export function withDraft(view: View, drafts: Drafts, key: string, edit: Edit): Drafts {
  const now = saved(view, key)
  const value = edit.value === declared(view, key) ? null : edit.value
  const rest = Object.fromEntries(Object.entries(drafts).filter(([k]) => k !== key))
  if (value === now.value && edit.hidden === now.hidden) return rest
  return { ...rest, [key]: { value, hidden: edit.hidden } }
}

export function changes(drafts: Drafts): Change[] {
  return Object.entries(drafts).map(([key, e]) => ({ key, ...e }))
}

export type Span = { text: string; start: number; end: number }

/** Puts `open` and `close` around the selection (or at the cursor) and keeps the selection inside. */
export function wrap({ text, start, end }: Span, open: string, close: string): Span {
  const inner = text.slice(start, end)
  return { text: text.slice(0, start) + open + inner + close + text.slice(end), start: start + open.length, end: start + open.length + inner.length }
}

/** Replaces the selection with `piece` and puts the cursor after it. */
export function insert({ text, start, end }: Span, piece: string): Span {
  const at = start + piece.length
  return { text: text.slice(0, start) + piece + text.slice(end), start: at, end: at }
}

/** Cuts a text into plain runs and {placeholders}, for highlighting. */
export function tokens(text: string): { text: string; value: boolean }[] {
  return text
    .split(/(\{\{[a-z0-9_.-]+\}\}|\{[a-z0-9_]+\})/)
    .filter((s) => s !== '')
    .map((s) => ({ text: s, value: /^\{.*\}$/.test(s) }))
}

export function isWebAddress(s: string): boolean {
  return /^https:\/\/[A-Za-z0-9.-]+\.[A-Za-z]{2,}([/?#:][^\s"<>{}\\`]*)?$/.test(s)
}

const PROBLEMS: Record<string, string> = {
  too_big: 'This text is too large.',
  too_deep: 'Too many styles inside each other.',
  unclosed_tag: 'The <{arg}> tag is not closed.',
  unopened_tag: 'The </{arg}> tag closes something that is not open.',
  bad_link: 'A link must be a full https address: {arg}',
  bad_nesting: '<{arg}> cannot be used inside this style.',
  unknown_value: 'There is no value called {{arg}}.',
  missing_value: 'This text must keep {{arg}}.',
  empty: 'This text would be empty.',
  too_long: 'Too long with the longest values ({arg}).',
  bad_label: 'A button label is one line of 1 to 32 characters and does not start with /.',
  duplicate_label: 'Two buttons of one keyboard are called «{arg}».',
  fixed_button: 'This button is needed and cannot be hidden.',
  unknown_key: 'This item no longer exists; reload the page.',
  bad_layout: 'This arrangement is out of date; reload the page.',
  row_full: 'A row cannot take more buttons.',
  too_many_buttons: 'There are too many buttons.',
  bad_button: 'This button is not complete.',
  bad_target: 'Choose what the button opens.',
  reply_link: 'A button of the keyboard under the chat box cannot open a link.',
  empty_keyboard: 'This keyboard needs at least one button.',
}

type T = (key: string, params?: Record<string, string | number>) => string

export function problemText(p: Problem, t: T, label: (name: string) => string): string {
  const arg = p.code === 'missing_value' && p.arg ? `${p.arg} (${label(p.arg)})` : (p.arg ?? '')
  const main = t(PROBLEMS[p.code] ?? 'Something went wrong', { arg })
  return p.hint ? `${main} ${t('Did you mean {{arg}}?', { arg: p.hint })}` : main
}

const REFUSALS: Record<string, string> = {
  changed: 'Someone else saved in the meantime. The latest texts are loaded; your changes are still here.',
  too_many: 'Too many requests. Wait a moment.',
  failed: 'Something went wrong',
}

/** A refusal of a write as a dictionary key or, for a problem, a full sentence. */
export function refusalText(e: unknown, t: T, label: (name: string) => string): string {
  if (!(e instanceof ApiError)) return t('Could not reach the server')
  if (e.code in PROBLEMS) return problemText({ code: e.code }, t, label)
  return t(REFUSALS[e.code] ?? e.message)
}
