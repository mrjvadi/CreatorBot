import { useState } from 'react'
import { ClipboardCheck } from 'lucide-react'
import { archive } from '../../../archiveApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { EmptyState, ErrorState, Pagination, Skeleton } from '../../../ui'
import { useLive } from '../shared'
import { ReviewGroupCard } from './ReviewGroupCard'

const SIZE = 5

// The review queue: one card per title, not one per file.
export function ArchiveReview({ onChanged }: { onChanged: () => void }) {
  const { t } = useT()
  const [page, setPage] = useState(1)
  const list = useLive(() => archive.reviewGroups(SIZE, (page - 1) * SIZE), [page], 20_000)
  if (list.loading) return <Skeleton.List rows={2} />
  if (list.error || !list.data) return <ErrorState error={list.error} onRetry={list.reload} />
  const done = () => {
    list.reload()
    onChanged()
  }
  if (list.data.groups.length === 0)
    return <EmptyState icon={ClipboardCheck} title={t('Nothing waits for review')}>{t('Posts whose title could not be read with confidence appear here before they reach the catalog.')}</EmptyState>
  return (
    <div className="ar-reviews">
      <p className="muted ar-bar">{t('{titles} titles · {files} files wait', { titles: n(list.data.total), files: n(list.data.files) })}</p>
      {list.data.groups.map((g) => <ReviewGroupCard key={g.group_key} group={g} onDone={done} />)}
      <Pagination page={page} pageSize={SIZE} total={list.data.total} onPage={setPage} />
    </div>
  )
}
