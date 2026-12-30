// The saved methods (movable) and the ones not set up yet.
import { Settings2 } from 'lucide-react'
import { useT } from '../i18n'
import { Empty, Switch } from '../ui'
import type { Kind, Method, Overview, PayApi } from './api'
import { moved } from './move'
import { SortableRow, useSortable } from './Sortable'
import { StateLine } from './StateLine'
import { useMethodActions } from './useMethods'

type Props = {
  api: PayApi
  overview: Overview
  canManage: boolean
  open: (kind: string) => void
  refresh: () => Promise<void>
  reordered: (methods: Method[]) => void
}

export function MethodList({ api, overview, canManage, open, refresh, reordered }: Props) {
  const { t } = useT()
  const act = useMethodActions(api, refresh)
  const known = new Map(overview.kinds.map((k) => [k.kind, k]))
  const saved = overview.methods.filter((m) => known.has(m.kind))
  const rest = overview.kinds.filter((k) => !saved.some((m) => m.kind === k.kind))
  const move = (from: number, to: number) => {
    const next = moved(saved, from, to)
    if (next === saved) return
    reordered(next)
    void act.reorder(next.map((m) => m.kind))
  }
  const drag = useSortable(move)
  const turn = (kind: Kind, m: Method | undefined, on: boolean) => {
    // Without its keys a method cannot be switched on: open it instead.
    const missing = !m && kind.fields.some((f) => f.required)
    if (on && missing) open(kind.kind)
    else void act.toggle(kind.kind, m, on)
  }
  const row = (kind: Kind, m: Method | undefined) => {
    const name = m?.label || kind.label
    return (
      <>
        <div className="pay-main">
          <strong>{name}</strong>
          {m?.label && <span className="muted small">{kind.label}</span>}
          {!m && <span className="muted small">{kind.note}</span>}
          <StateLine kind={kind} method={m} />
        </div>
        <Switch compact ariaLabel={t('Offer {name} to customers', { name })} checked={m?.enabled ?? false} disabled={!canManage || act.busy !== ''} onChange={(on) => turn(kind, m, on)} />
        <button type="button" className="secondary sm pay-open" onClick={() => open(kind.kind)}>
          <Settings2 aria-hidden /> {canManage ? t('Settings') : t('Open it')}
        </button>
      </>
    )
  }
  return (
    <div className="page-stack">
      {saved.length === 0 ? (
        <Empty title={t('No payment method is set up')}>
          <p>{t('Choose one below, fill in what it asks and switch it on.')}</p>
        </Empty>
      ) : (
        <ul className="card pad-0 pay-list" aria-label={t('Your methods, in the order customers see them')}>
          {saved.map((m, i) => (
            <SortableRow key={m.kind} drag={drag(i)} index={i} count={saved.length} name={m.label || known.get(m.kind)!.label} onMove={move} disabled={!canManage || act.busy !== ''}>
              {row(known.get(m.kind)!, m)}
            </SortableRow>
          ))}
        </ul>
      )}
      {rest.length > 0 && (
        <section>
          <h2 className="pay-section">{t('Other methods you can add')}</h2>
          <ul className="card pad-0 pay-list">
            {rest.map((k) => (
              <li key={k.kind} className="pay-row">
                {row(k, undefined)}
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  )
}
