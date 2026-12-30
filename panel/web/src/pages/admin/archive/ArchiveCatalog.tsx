import { useState } from 'react'
import { ChevronDown, Film } from 'lucide-react'
import { archive, type AssetGroup, type CatalogItem } from '../../../archiveApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { EmptyState, ErrorState, Pagination, SearchBox, Skeleton, StatusChip } from '../../../ui'
import { FilterChips, useHashQuery, useLive, usePageSize } from '../shared'
import { QualityChip, VariantTag } from './chips'
import { counts } from './groups'
import { SeasonGrid } from './SeasonGrid'
import { WithdrawDialog } from './WithdrawDialog'

// One title of the catalog: closed it is a line, open it shows every season,
// episode and quality. Pressing a published quality offers to withdraw it.
function TitleCard({ group, open, onToggle, onPick }: { group: AssetGroup; open: boolean; onToggle: () => void; onPick: (a: CatalogItem) => void }) {
  const { t } = useT()
  const c = counts(group.items)
  const live = group.items.filter((a) => a.state === 'published').length
  const gone = group.items.length - live
  return (
    <li className={'ar-title-card' + (open ? ' is-open' : '')}>
      <button type="button" className="ar-title-head" aria-expanded={open} onClick={onToggle}>
        <ChevronDown aria-hidden className="ar-chev" />
        <span className="ar-item">
          <span className="ar-title">{group.title}{group.year ? <span className="muted"> ({n(group.year, { useGrouping: false })})</span> : null}</span>
          <span className="ar-sub muted">
            {group.kind === 'film' ? t('Film') : t('{s} seasons · {e} episodes', { s: n(c.seasons), e: n(c.episodes) })} · {t('{n} files', { n: n(c.files) })}
          </span>
        </span>
        {gone > 0 && <StatusChip tone="neutral">{t('{n} withdrawn', { n: n(gone) })}</StatusChip>}
        <StatusChip tone={live > 0 ? 'ok' : 'neutral'}>{t('{n} published', { n: n(live) })}</StatusChip>
      </button>
      {open && (
        <div className="ar-title-body">
          <SeasonGrid
            items={group.items}
            chip={(a) => (
              <button type="button" className={'ar-chip' + (a.state === 'withdrawn' ? ' is-gone' : '')} disabled={a.state === 'withdrawn'} onClick={() => onPick(a)}
                title={a.state === 'withdrawn' ? t('Withdrawn') : t('Withdraw from the catalog')}>
                <QualityChip quality={a.quality} /><VariantTag variant={a.variant} />
              </button>
            )}
          />
          <p className="muted ar-hint">{t('Press a quality to withdraw that file from the catalog.')}</p>
        </div>
      )}
    </li>
  )
}

export function ArchiveCatalog({ onChanged }: { onChanged: () => void }) {
  const { t } = useT()
  const size = usePageSize()
  const [qs, setQs] = useHashQuery()
  const q = qs.get('q') ?? ''
  const state = qs.get('state') ?? ''
  const [page, setPage] = useState(1)
  const [target, setTarget] = useState<CatalogItem | null>(null)
  const [open, setOpen] = useState<string | null | undefined>(undefined)
  const list = useLive(() => archive.assetGroups(q, state, size, (page - 1) * size), [q, state, page, size], 30_000)
  const filter = (patch: Record<string, string | null>) => {
    setPage(1)
    setQs(patch, true)
  }
  if (list.error) return <ErrorState error={list.error} onRetry={list.reload} />
  const groups = list.data?.groups ?? []
  const opened = open === undefined ? groups[0]?.group_key : open
  return (
    <div className="dt-wrap">
      <div className="toolbar">
        <SearchBox value={q} onSearch={(v) => filter({ q: v })} label={t('Search the catalog')} placeholder={t('Title…')} />
        <FilterChips label={t('State')} value={state} onChange={(id) => filter({ state: id })} items={[{ id: '', label: t('All') }, { id: 'published', label: t('Published') }, { id: 'withdrawn', label: t('Withdrawn') }]} />
      </div>
      <div className="dt-results" aria-busy={list.loading}>
        {list.loading ? <div className="dt-loading"><Skeleton.List rows={4} /></div> : groups.length === 0 ? (
          <div className="dt-empty"><EmptyState icon={Film} title={q || state ? t('Nothing matches this search') : t('The catalog is empty')}>{t('Published films and episodes appear here.')}</EmptyState></div>
        ) : (
          <ul className="ar-titles" aria-label={t('Catalog')}>
            {groups.map((g) => <TitleCard key={g.group_key} group={g} open={opened === g.group_key} onToggle={() => setOpen(opened === g.group_key ? null : g.group_key)} onPick={setTarget} />)}
          </ul>
        )}
      </div>
      {!list.loading && <Pagination page={page} pageSize={size} total={list.data?.total ?? 0} onPage={setPage} />}
      <WithdrawDialog item={target} onClose={() => setTarget(null)} onDone={() => { list.reload(); onChanged() }} />
    </div>
  )
}
