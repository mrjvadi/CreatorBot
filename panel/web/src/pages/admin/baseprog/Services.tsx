import { useState } from 'react'
import { Boxes } from 'lucide-react'
import type { adminBaseProg } from '../../../api'
import type { ServiceAccess } from '../../../baseProgAccessApi'
import { useT } from '../../../i18n'
import { EmptyState, Notice } from '../../../ui'
import { FilterChips } from '../shared'
import { ServiceCard } from './ServiceCard'

type Catalog = Awaited<ReturnType<typeof adminBaseProg.services>>

const FILTERS: [string, string, (s: ServiceAccess) => boolean][] = [
  ['all', 'All', () => true],
  ['public', 'Public', (s) => s.public],
  ['private', 'Private only', (s) => s.private && !s.public],
  ['off', 'Off', (s) => !s.private && !s.public],
  ['blocked', 'Cannot be switched on', (s) => !!s.blocked],
]

export function Services({ catalog, canEdit, onChange }: { catalog: Catalog; canEdit: boolean; onChange: () => void }) {
  const { t } = useT()
  const [filter, setFilter] = useState('all')
  const all = catalog.services ?? []
  const match = FILTERS.find(([id]) => id === filter)![2]
  const shown = all.filter(match)
  return (
    <>
      {catalog.state === 'unavailable' && <Notice tone="warn">{t('baseProg discovery is unavailable')}</Notice>}
      <p className="muted small bp-note">{t('Bots use public services only.')}{!canEdit && ' ' + t('Only a platform admin can change these.')}</p>
      <FilterChips label={t('Filter services')} value={filter} onChange={setFilter}
        items={FILTERS.map(([id, label, test]) => ({ id, label: t(label), count: all.filter(test).length }))} />
      {shown.length === 0 ? <EmptyState icon={Boxes} title={t('No service matches this filter.')} /> : (
        <div className="bp-grid">
          {shown.map((s) => (
            <ServiceCard key={s.name} service={s} offer={catalog.offers?.[s.name]} offers={!!catalog.offers} canEdit={canEdit} onChange={onChange} />
          ))}
        </div>
      )}
    </>
  )
}
