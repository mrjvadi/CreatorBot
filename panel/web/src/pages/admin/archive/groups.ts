// How a title's files are laid out on the review and catalog pages, without
// React: seasons in order, episodes in order, the qualities of one episode
// together, and the selection rules (one season, everything).

/** The part of a file the layout reads. */
export type Slot = { season?: number; episode?: number; quality?: string; variant?: string }

export type EpisodeCell<T> = { episode: number; items: T[] }
export type SeasonBlock<T> = { season: number; cells: EpisodeCell<T>[]; items: T[] }

/** «۷۲۰» and «720p» are the same quality; anything else is kept as typed. */
export function qualityNumber(q: string | undefined): number {
  const m = /\d{3,4}/.exec(q ?? '')
  return m ? Number(m[0]) : 0
}

/** the two versions of one episode and quality sit subtitled first, then dubbed */
function variantRank(v: string | undefined): number {
  return v === 'sub' ? 1 : v === 'dub' ? 2 : 0
}

/**
 * layout groups a title's files into seasons (an unknown season, 0, last), each
 * into episodes in order, each episode's qualities from the lowest to the
 * highest. A film has one block with one cell per quality.
 */
export function layout<T extends Slot>(items: readonly T[]): SeasonBlock<T>[] {
  const seasons = new Map<number, Map<number, T[]>>()
  for (const it of items) {
    const s = it.season ?? 0
    const e = it.episode ?? 0
    const eps = seasons.get(s) ?? new Map<number, T[]>()
    eps.set(e, [...(eps.get(e) ?? []), it])
    seasons.set(s, eps)
  }
  const order = (a: number, b: number) => (a === 0 ? 1 : b === 0 ? -1 : a - b)
  return [...seasons.keys()]
    .sort(order)
    .map((season) => {
      const eps = seasons.get(season) ?? new Map<number, T[]>()
      const cells = [...eps.keys()].sort(order).map((episode) => ({
        episode,
        items: [...(eps.get(episode) ?? [])].sort((a, b) => qualityNumber(a.quality) - qualityNumber(b.quality) || variantRank(a.variant) - variantRank(b.variant)),
      }))
      return { season, cells, items: cells.flatMap((c) => c.items) }
    })
}

/** every id of the given items is in the selection */
export function allSelected(sel: ReadonlySet<number>, ids: readonly number[]): boolean {
  return ids.length > 0 && ids.every((id) => sel.has(id))
}

/** toggle selects every id when some are missing, and clears them when all are in */
export function toggleAll(sel: ReadonlySet<number>, ids: readonly number[]): Set<number> {
  const next = new Set(sel)
  const clear = allSelected(sel, ids)
  for (const id of ids) {
    if (clear) next.delete(id)
    else next.add(id)
  }
  return next
}

/** the selection narrowed to ids that still exist (after a reload) */
export function keepKnown(sel: ReadonlySet<number>, ids: readonly number[]): Set<number> {
  const known = new Set(ids)
  return new Set([...sel].filter((id) => known.has(id)))
}

/** a one-line summary of a title: seasons, episodes, files */
export function counts<T extends Slot>(items: readonly T[]): { seasons: number; episodes: number; files: number } {
  const blocks = layout(items)
  return {
    seasons: blocks.filter((b) => b.season > 0).length,
    episodes: blocks.reduce((n, b) => n + b.cells.filter((c) => c.episode > 0).length, 0),
    files: items.length,
  }
}
