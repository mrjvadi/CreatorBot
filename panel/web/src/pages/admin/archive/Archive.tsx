import { useEffect } from 'react'
import { archive, ARCHIVE_DOWN } from '../../../archiveApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { ErrorState, PageHeader, Skeleton, Tabs } from '../../../ui'
import { useHashQuery, useLive } from '../shared'
import { ArchiveDown } from './ArchiveSetup'
import { ArchiveSources } from './ArchiveSources'
import { ArchivePipeline } from './ArchivePipeline'
import { ArchiveReview } from './ArchiveReview'
import { ArchiveCatalog } from './ArchiveCatalog'
import { ArchiveStatus } from './ArchiveStatus'
import '../../../styles/pages/admin.css'
import '../../../styles/pages/archive.css'

function TabLabel({ text, count }: { text: string; count: number }) {
  return (
    <>
      {text}
      {count > 0 && <span className="ar-count">{n(count)}</span>}
    </>
  )
}

const TABS = ['sources', 'queue', 'review', 'catalog', 'status'] as const
type Tab = (typeof TABS)[number]

// «آرشیو مشترک»: the operator's view of the platform archive that mediaarchive
// fills from source channels (mediaarchive/SPEC.md §5).
export function AdminArchivePage() {
  const { t } = useT()
  const [qs, setQs] = useHashQuery()
  const stats = useLive(() => archive.stats(), [], 20_000)
  const tab: Tab = TABS.find((x) => x === qs.get('tab')) ?? 'sources'
  useEffect(() => {
    document.title = t('Shared archive')
  }, [t])

  const head = <PageHeader title={t('Shared archive')} lead={t('Source channels, the work queue, review and the catalog the bots build from.')} />
  if (stats.loading) return <>{head}<Skeleton.List rows={3} /></>
  if (stats.error === ARCHIVE_DOWN) return <>{head}<ArchiveDown onRetry={stats.reload} /></>
  if (stats.error || !stats.data) return <>{head}<ErrorState error={stats.error} onRetry={stats.reload} /></>

  const by = stats.data.by_state
  const review = by.review ?? 0
  const trouble = (by.failed ?? 0) + (by.uncertain ?? 0)
  const tabNames: Record<Tab, string> = { sources: t('Sources'), queue: t('Work queue'), review: t('Review'), catalog: t('Catalog'), status: t('Status') }
  const items = [
    { id: 'sources', label: t('Sources') },
    { id: 'queue', label: <TabLabel text={t('Work queue')} count={trouble} /> },
    { id: 'review', label: <TabLabel text={t('Review')} count={review} /> },
    { id: 'catalog', label: t('Catalog') },
    { id: 'status', label: t('Status') },
  ]
  return (
    <>
      {head}
      <Tabs items={items} value={tab} label={t('Shared archive')} onChange={(id) => setQs({ tab: id === 'sources' ? null : id, state: null, reason: null })} />
      <div className="ar-panel" role="tabpanel" aria-label={tabNames[tab]}>
        {tab === 'sources' && <ArchiveSources />}
        {tab === 'queue' && <ArchivePipeline stats={stats.data} />}
        {tab === 'review' && <ArchiveReview onChanged={stats.reload} />}
        {tab === 'catalog' && <ArchiveCatalog onChanged={stats.reload} />}
        {tab === 'status' && <ArchiveStatus stats={stats.data} onReload={stats.reload} />}
      </div>
    </>
  )
}

