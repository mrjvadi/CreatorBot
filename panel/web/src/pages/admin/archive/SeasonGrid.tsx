import type { ReactNode } from 'react'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { layout, type EpisodeCell, type Slot } from './groups'

type Props<T extends Slot> = {
  items: readonly T[]
  /** one quality of one episode, or one film file */
  chip: (item: T) => ReactNode
  /** the episode's label; a button when the page lets the label pick all its qualities */
  cellLabel?: (cell: EpisodeCell<T>, text: string) => ReactNode
  /** what sits beside a season's heading (select the season) */
  seasonTools?: (season: number, items: T[]) => ReactNode
}

// The seasons of one title, each a wrapping row of episodes; the qualities of
// one episode sit together in one pill. A film is one row of qualities.
export function SeasonGrid<T extends Slot>({ items, chip, cellLabel, seasonTools }: Props<T>) {
  const { t } = useT()
  const blocks = layout(items)
  const film = blocks.length === 1 && blocks[0]!.season === 0 && blocks[0]!.cells.every((c) => c.episode === 0)
  if (film)
    return (
      <div className="ar-season">
        <div className="ar-eps">
          {blocks[0]!.items.map((it, i) => <span key={i} className="ar-ep ar-ep-solo">{chip(it)}</span>)}
        </div>
      </div>
    )
  return (
    <div className="ar-seasons">
      {blocks.map((b) => (
        <section key={b.season} className="ar-season" aria-label={b.season > 0 ? t('Season {n}', { n: n(b.season) }) : t('Season unknown')}>
          <header className="ar-season-head">
            <h4 className="ar-h4">{b.season > 0 ? t('Season {n}', { n: n(b.season) }) : t('Season unknown')}</h4>
            <span className="muted ar-season-n">{t('{n} episodes', { n: n(b.cells.length) })}</span>
            {seasonTools?.(b.season, b.items)}
          </header>
          <div className="ar-eps">
            {b.cells.map((c) => {
              const text = c.episode > 0 ? t('Ep {n}', { n: n(c.episode) }) : t('Episode unknown')
              return (
                <span key={c.episode} className="ar-ep" role="group" aria-label={text}>
                  {cellLabel ? cellLabel(c, text) : <span className="ar-ep-n">{text}</span>}
                  {c.items.map((it, i) => <span key={i} className="ar-ep-q">{chip(it)}</span>)}
                </span>
              )
            })}
          </div>
        </section>
      ))}
    </div>
  )
}
