import type { ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import { Link } from '../lib'
import { Card } from '../components/ui/card'

export type Tone = 'blue' | 'violet' | 'teal' | 'amber' | 'danger'

// StatTile is the KPI card: tinted, an icon tile, a label, one big value and a
// note. With `to` the whole card is a link. Never pass an invented trend.
export function StatTile({ icon: Icon, label, value, note, tone = 'blue', to }: { icon?: LucideIcon; label: string; value: ReactNode; note?: string; tone?: Tone; to?: string }) {
  const body = (
    <>
      <div className="tile-top">
        {Icon && (
          <span className="tile-ico" aria-hidden>
            <Icon />
          </span>
        )}
        <span className="tile-label">{label}</span>
      </div>
      <div className="tile-value">{value}</div>
      {note && <div className="tile-note">{note}</div>}
    </>
  )
  const cls = 'tile tone-' + tone
  return to ? (
    <Link to={to} className={cls}>
      {body}
    </Link>
  ) : (
    <Card className={cls + ' nil:gap-0'}>{body}</Card>
  )
}
