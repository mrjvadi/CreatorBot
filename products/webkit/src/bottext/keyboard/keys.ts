// The keys the keyboards are saved under, beside the texts (kit/bottext).

import type { OwnItem, View } from '../api'
import { layoutString } from './layout'

export const LAYOUT = '~layout.'
export const OWN = '~own.'
export const STYLE = '~style.'
export const LABEL = '~label.'
export const TEXT = '~text.'
export const ICON = '~icon.'

export type OwnDef = Pick<OwnItem, 'kind' | 'url' | 'screen' | 'style' | 'icon' | 'removed'>

/** An own button as it is saved, always written the same way so drafts compare. */
export function defString(d: OwnDef): string {
  return JSON.stringify({ kind: d.kind, url: d.url || undefined, screen: d.screen || undefined, style: d.style || undefined, icon: d.icon || undefined, removed: d.removed || undefined })
}

export function savedKeyboard(view: View, key: string): string | null {
  if (key.startsWith(LAYOUT)) {
    const screen = view.screens.find((s) => s.id === key.slice(LAYOUT.length))
    return screen?.custom ? layoutString(screen.layout) : null
  }
  if (key.startsWith(STYLE)) return view.buttons.find((b) => b.key === key.slice(STYLE.length))?.color || null
  if (key.startsWith(ICON)) return view.buttons.find((b) => b.key === key.slice(ICON.length))?.icon || null
  const own = (prefix: string) => (key.startsWith(prefix) ? view.own.find((o) => o.id === key.slice(prefix.length)) : undefined)
  const def = own(OWN)
  if (def) return defString(def)
  return own(LABEL)?.label ?? own(TEXT)?.text ?? null
}
