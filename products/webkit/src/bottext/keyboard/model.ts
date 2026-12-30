// The keyboards as they would be with the unsaved drafts.

import type { ButtonItem, OwnItem, Preview, ScreenItem, ScreenKey, View } from '../api'
import type { Drafts } from '../edit'
import { ICON, LABEL, LAYOUT, OWN, STYLE, TEXT, type OwnDef } from './keys'
import { DATA, isOwn, parseLayout, type Layout } from './layout'

export function layoutOf(drafts: Drafts, screen: ScreenItem): Layout {
  const draft = drafts[LAYOUT + screen.id]
  if (!draft) return screen.layout
  return draft.value === null ? screen.default : parseLayout(draft.value)
}

export type Own = OwnDef & Pick<OwnItem, 'id' | 'label' | 'label_fallback' | 'text' | 'text_fallback'>

export function ownOf(view: View, drafts: Drafts, id: string): Own | undefined {
  const stored = view.own.find((o) => o.id === id)
  const def = drafts[OWN + id]?.value
  if (!stored && !def) return undefined
  const base = stored ?? { id, label: null, label_fallback: '', text: null, text_fallback: '', kind: 'link' as const, url: '', screen: '', style: '', icon: '', removed: false }
  const parsed = def ? (JSON.parse(def) as Partial<OwnDef>) : undefined
  return {
    id,
    kind: parsed?.kind ?? base.kind,
    url: parsed ? (parsed.url ?? '') : base.url,
    screen: parsed ? (parsed.screen ?? '') : base.screen,
    style: parsed ? (parsed.style ?? '') : base.style,
    icon: parsed ? (parsed.icon ?? '') : base.icon,
    removed: parsed ? !!parsed.removed : base.removed,
    label: drafts[LABEL + id] ? drafts[LABEL + id]!.value : base.label,
    label_fallback: base.label_fallback,
    text: drafts[TEXT + id] ? drafts[TEXT + id]!.value : base.text,
    text_fallback: base.text_fallback,
  }
}

export const buttonOf = (view: View, key: string): ButtonItem | undefined => view.buttons.find((b) => b.key === key)

export function colourOf(view: View, drafts: Drafts, key: string): string {
  if (isOwn(key)) return ownOf(view, drafts, key.slice(1))?.style ?? ''
  const button = buttonOf(view, key)
  const draft = drafts[STYLE + key]
  const chosen = draft ? (draft.value ?? '') : (button?.color ?? '')
  return chosen === 'none' ? '' : chosen || (button?.style ?? '')
}

/** The custom emoji before an item's label, '' for none. */
export function iconOf(view: View, drafts: Drafts, id: string): string {
  if (isOwn(id)) return ownOf(view, drafts, id.slice(1))?.icon ?? ''
  const draft = drafts[ICON + id]
  return draft ? (draft.value ?? '') : (buttonOf(view, id)?.icon ?? '')
}

export function labelOfItem(view: View, drafts: Drafts, id: string): string {
  if (isOwn(id)) {
    const own = ownOf(view, drafts, id.slice(1))
    return own?.label || own?.label_fallback || ''
  }
  const button = buttonOf(view, id)
  const draft = drafts[id]
  return (draft ? draft.value : button?.value) ?? button?.default ?? id
}

/** The sample rows a screen builds from its data. */
export function samples(screen: ScreenItem): string[] {
  return screen.rows.flat().flatMap((k) => (k.label === undefined ? [] : [k.label]))
}

/** Why the bot does not send an item now: a switched-off feature. */
export function switchedOff(view: View, drafts: Drafts, id: string): boolean {
  if (id === DATA) return false
  if (!isOwn(id)) return !!buttonOf(view, id)?.off
  return !view.own_on || !ownOf(view, drafts, id.slice(1))
}

/** The demo phone's view and labels with the drafted keyboards in place. */
export function drafted(view: View, preview: Preview, drafts: Drafts): { view: View; preview: Preview } {
  const buttons = { ...preview.buttons }
  const screens = view.screens.map((screen) => {
    const data = screen.rows.filter((r) => r.some((k) => k.label !== undefined))
    const byKey = new Map(screen.rows.flat().map((k) => [k.key, k]))
    const rows = layoutOf(drafts, screen).rows.flatMap((row): ScreenKey[][] => {
      if (row.includes(DATA)) return data
      const keys = row.flatMap((id): ScreenKey[] => {
        if (switchedOff(view, drafts, id)) return []
        if (!isOwn(id)) {
          const hidden = preview.buttons[id]?.hidden && !drafts[LAYOUT + screen.id]
          const known = byKey.get(id) ?? declaredKey(view, id)
          return hidden || !known ? [] : [known]
        }
        const own = ownOf(view, drafts, id.slice(1))
        if (!own || own.removed || (screen.reply && own.kind === 'link')) return []
        buttons[id] = { label: labelOfItem(view, drafts, id), hidden: false }
        return [{ key: id, to: own.kind === 'screen' ? own.screen : '' }]
      })
      return keys.length ? [keys.map((k) => ({ ...k, icon: iconOf(view, drafts, k.key) }))] : []
    })
    return { ...screen, rows }
  })
  return { view: { ...view, screens }, preview: { ...preview, buttons } }
}

/** Where a declared button leads, from any screen that has it. */
export function declaredKey(view: View, key: string): ScreenKey | undefined {
  return view.screens.flatMap((s) => s.rows.flat()).find((k) => k.key === key)
}
