// Search and grouping of the feature list; the server's order is kept.

import type { Feature } from './api'

// Arabic yeh/kaf and the zero-width non-joiner are what Persian keyboards disagree on.
const fold = (s: string) => s.replaceAll('ي', 'ی').replaceAll('ك', 'ک').replaceAll('\u200c', ' ').toLowerCase().trim()

export function grouped(items: Feature[], query: string): { group: string; items: Feature[] }[] {
  const q = fold(query)
  const out: { group: string; items: Feature[] }[] = []
  for (const f of items) {
    if (q && !fold(`${f.fa} ${f.help_fa} ${f.group}`).includes(q)) continue
    const g = out.find((x) => x.group === f.group)
    if (g) g.items.push(f)
    else out.push({ group: f.group, items: [f] })
  }
  return out
}

/** The nearest parent that is off, which keeps this feature off too. */
export function blocker(all: Feature[], f: Feature): Feature | undefined {
  for (let p = all.find((x) => x.key === f.parent); p; p = all.find((x) => x.key === p?.parent)) {
    if (!p.on) return p
  }
  return undefined
}

/** How far a feature is indented: the parents listed above it in its group. */
export function depth(all: Feature[], f: Feature): number {
  let d = 0
  for (let p = all.find((x) => x.key === f.parent); p?.group === f.group; p = all.find((x) => x.key === p?.parent)) d++
  return d
}
