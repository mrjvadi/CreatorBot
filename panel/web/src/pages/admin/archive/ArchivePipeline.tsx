import { useState } from 'react'
import { MessageSquareText, RotateCcw, RefreshCw, ListChecks } from 'lucide-react'
import { archive, type ItemState, type PipelineItem, type Stats } from '../../../archiveApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Button, Confirm, DataTable, Dialog, EmptyState, ErrorState, Pagination, Select, StatusChip, useToast, type Column } from '../../../ui'
import { FilterChips, useHashQuery, useLive, usePageSize } from '../shared'
import { episodeCode, REASON_CODES, reasonText, STATE_ORDER, STATE_TONE, stateLabel } from './model'
import { errorOf, useWrite } from './useWrite'

const RETRYABLE: ItemState[] = ['failed', 'uncertain']

function ItemName({ it }: { it: PipelineItem }) {
  const { t } = useT()
  const code = episodeCode(it.meta)
  return (
    <span className="ar-item">
      <span className="ar-title">{it.meta.title || t('No title yet')}</span>
      <span className="ar-sub muted"><bdi dir="ltr">#{n(it.post_id, { useGrouping: false })}</bdi>{code && <> · <bdi dir="ltr">{code}</bdi></>}</span>
    </span>
  )
}

export function ArchivePipeline({ stats }: { stats: Stats }) {
  const { t } = useT()
  const toast = useToast()
  const w = useWrite()
  const size = usePageSize()
  const [qs, setQs] = useHashQuery()
  const state = qs.get('state') ?? ''
  const reason = qs.get('reason') ?? ''
  const [page, setPage] = useState(1)
  const [transcript, setTranscript] = useState<PipelineItem | null>(null)
  const [retrying, setRetrying] = useState<PipelineItem | null>(null)
  const list = useLive(() => archive.items({ state, reason, limit: size, offset: (page - 1) * size }), [state, reason, page, size], 15_000)
  const filter = (patch: Record<string, string | null>) => {
    setPage(1)
    setQs(patch, true)
  }
  const chips = [{ id: '', label: t('All'), count: Object.values(stats.by_state).reduce((a, b) => a + (b ?? 0), 0) }, ...STATE_ORDER.filter((s) => (stats.by_state[s] ?? 0) > 0 || s === state).map((s) => ({ id: s, label: stateLabel(s, t), count: stats.by_state[s] ?? 0 }))]

  const retry = async (it: PipelineItem) => {
    const ok = await w.run('retry' + it.id, async () => {
      await archive.retry(it.id)
      toast('ok', t('The item is back in the queue'))
    })
    if (ok) {
      setRetrying(null)
      list.reload()
    }
  }
  const columns: Column<PipelineItem>[] = [
    { key: 'item', header: t('Post'), primary: true, cell: (it) => <ItemName it={it} /> },
    { key: 'state', header: t('State'), status: true, cell: (it) => <StatusChip tone={STATE_TONE[it.state]}>{stateLabel(it.state, t)}</StatusChip> },
    { key: 'why', header: t('Why'), cell: (it) => reasonText(it.reason, t) || '—' },
    { key: 'tries', header: t('Tries'), align: 'end', nowrap: true, cell: (it) => n(it.attempts) },
  ]
  const actions = (it: PipelineItem) => (
    <div className="ar-row-actions">
      {it.transcript && <Button size="sm" variant="ghost" icon={MessageSquareText} onClick={() => setTranscript(it)}>{t('Bot conversation')}</Button>}
      {RETRYABLE.includes(it.state) && <Button size="sm" variant="secondary" icon={RotateCcw} loading={w.busy === 'retry' + it.id} onClick={() => (it.state === 'uncertain' ? setRetrying(it) : retry(it))}>{t('Retry')}</Button>}
      {errorOf(w.error, 'retry' + it.id) && <span className="ar-err" role="alert">{errorOf(w.error, 'retry' + it.id)}</span>}
    </div>
  )
  const reprocess = async () => {
    const ok = await w.run('reprocess', async () => {
      const r = await archive.reprocess()
      toast('ok', r.queued > 0 ? t('{n} posts were queued to be read again', { n: n(r.queued) }) : t('No skipped post is waiting to be read again'))
    })
    if (ok) list.reload()
  }
  const toolbar = (
    <>
      <FilterChips label={t('State')} items={chips} value={state} onChange={(id) => filter({ state: id })} />
      <Select className="ar-toolbar-select" aria-label={t('Reason')} value={reason} onChange={(e) => filter({ reason: e.target.value })}>
        <option value="">{t('Any reason')}</option>
        {REASON_CODES.map((r) => <option key={r} value={r}>{reasonText(r, t)}</option>)}
      </Select>
      <Button size="sm" variant="secondary" icon={RefreshCw} loading={w.busy === 'reprocess'} onClick={reprocess}
        title={t('Reads the posts skipped for having no file or bot link again; nothing already forwarded is repeated.')}>{t('Reprocess')}</Button>
      {errorOf(w.error, 'reprocess') && <span className="ar-err" role="alert">{errorOf(w.error, 'reprocess')}</span>}
    </>
  )
  if (list.error) return <ErrorState error={list.error} onRetry={list.reload} />
  return (
    <>
      <DataTable
        caption={t('Work queue')}
        columns={columns}
        rows={list.data?.items ?? []}
        rowKey={(it) => String(it.id)}
        actions={actions}
        pending={list.loading}
        toolbar={toolbar}
        empty={<EmptyState icon={ListChecks} title={state || reason ? t('Nothing matches these filters') : t('The queue is empty')}>{t('Posts appear here as the sources are read.')}</EmptyState>}
        footer={<Pagination page={page} pageSize={size} total={list.data?.total ?? 0} onPage={setPage} />}
      />
      <Dialog open={!!transcript} onClose={() => setTranscript(null)} title={t('Bot conversation')} actions={<Button variant="secondary" onClick={() => setTranscript(null)}>{t('Close')}</Button>}>
        <pre className="ar-transcript" dir="ltr">{transcript?.transcript}</pre>
      </Dialog>
      <Confirm
        open={!!retrying}
        danger
        title={t('Retry an uncertain item?')}
        consequence={t('A send to Telegram may already have happened. Retrying can post the same file twice.')}
        body={<p className="muted">{t('Look at the central group first; retry only if the file is not there.')}</p>}
        confirmLabel={t('Retry anyway')}
        busy={!!retrying && w.busy === 'retry' + retrying.id}
        onConfirm={() => retrying && retry(retrying)}
        onClose={() => setRetrying(null)}
      />
    </>
  )
}
