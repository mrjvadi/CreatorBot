// The /api/texts wire types (products/kit/bottext) and the calls on them.

import type { Call } from '../api'
import type { Layout } from './keyboard/layout'

export type NodeData = {
  type: 'text' | 'var' | 'key' | 'el' | 'emoji'
  tag?: string
  text?: string
  name?: string
  host?: string
  href?: string
  children?: NodeData[]
}

export type Failure = { reason: string; at: string }
export type VarDecl = { name: string; label: string; sample: string; kind: string }
export type TextItem = {
  key: string
  group: string
  title: string
  when: string
  default: string
  value: string | null
  max: number
  required: string[]
  vars: VarDecl[]
  failure?: Failure
}
export type ButtonItem = {
  key: string
  default: string
  value: string | null
  hidden: boolean
  /** Needed by the flow: it moves and is renamed, but stays. `why` says what for. */
  fixed: boolean
  why: '' | 'back' | 'pay' | 'join'
  /** The declared colour and the owner's ('' keeps it, 'none' takes it away). */
  style: string
  color: string
  /** The custom emoji id before the label, '' for none. */
  icon: string
  /** A switched-off feature: it keeps its place and is not sent. */
  off: boolean
  failure?: Failure
}
export type ScreenKey = {
  key: string
  to: string
  label?: string
  /** Set by the demo from the drafts. */
  icon?: string
  /** Telegram's button colour: primary, success or danger. */
  style?: string
}
export type ScreenItem = {
  id: string
  text: string
  reply: boolean
  confirm: boolean
  /** A notice: it cannot carry buttons. */
  no_keys?: boolean
  rows: ScreenKey[][]
  /** The keyboard in force by item (see keyboard/layout.ts) and the declared one. */
  layout: Layout
  default: Layout
  custom: boolean
}
export type OwnKind = 'link' | 'screen' | 'text'
export type OwnItem = {
  id: string
  kind: OwnKind
  url: string
  screen: string
  style: string
  icon: string
  removed: boolean
  label: string | null
  label_fallback: string
  text: string | null
  text_fallback: string
}
export type Language = { code: string; name: string; dir: 'rtl' | 'ltr' }
export type View = {
  version: number
  start: string
  texts: TextItem[]
  buttons: ButtonItem[]
  screens: ScreenItem[]
  /** The language shown and edited, and the one the bot speaks. */
  lang: string
  bot_lang: string
  languages: Language[]
  own: OwnItem[]
  targets: { screen: string; title: string }[]
  limits: { row_inline: number; row_reply: number; total: number; own: number }
  /** The "own buttons" feature switch. */
  own_on: boolean
  /** The product offers custom emoji (kit/emojilib). */
  emoji: boolean
  own_vars: VarDecl[]
  /** How many texts the owner changed only in another language, by its code. */
  elsewhere: Record<string, number>
}

export type Problem = { key?: string; code: string; arg?: string; hint?: string }
export type TextPreview = { nodes: NodeData[]; length: number; longest: number; problem?: Problem }
export type ButtonPreview = { label: string; hidden: boolean; problem?: Problem }
export type Preview = { texts: Record<string, TextPreview>; buttons: Record<string, ButtonPreview>; problems: Record<string, Problem> }

export type Edit = { value: string | null; hidden: boolean }
export type Change = Edit & { key: string }
export type Revision = Edit & { id: number; actor: number; at: string }

export type Preset = '' | 'long_name' | 'symbols' | 'no_username' | 'zero_balance'

export type TextsApi = {
  load: () => Promise<View>
  save: (version: number, changes: Change[]) => Promise<View>
  reset: (version: number, key: string) => Promise<View>
  preview: (drafts: Change[], preset: Preset) => Promise<Preview>
  history: (key: string) => Promise<{ items: Revision[] }>
  restore: (version: number, key: string, revision: number) => Promise<View>
}

/** lang is the bot language to edit ('' for the bot's own), ui the panel's. */
export function createTextsApi(call: Call, lang = '', ui = ''): TextsApi {
  const one = (key: string) => `api/texts/${encodeURIComponent(key)}`
  const query = (extra: Record<string, string> = {}) => {
    const q = new URLSearchParams(Object.entries({ ...extra, lang, ui }).filter(([, v]) => v !== '')).toString()
    return q && `?${q}`
  }
  const body = <T extends object>(b: T) => (lang ? { ...b, lang } : b)
  return {
    load: () => call('GET', `api/texts${query()}`),
    save: (version, changes) => call('PUT', `api/texts${query()}`, body({ version, changes })),
    reset: (version, key) => call('DELETE', `${one(key)}${query({ version: String(version) })}`),
    preview: (drafts, preset) => call('POST', 'api/texts/preview', body({ drafts, preset })),
    history: (key) => call('GET', `${one(key)}/history${query()}`),
    restore: (version, key, revision) => call('POST', `${one(key)}/restore${query()}`, body({ version, revision })),
  }
}
