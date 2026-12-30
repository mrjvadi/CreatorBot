import { useState } from 'react'
import { Activity } from 'lucide-react'
import { agentApi, type Outcome, type Run } from '../../../agentApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Card, DataTable, DateText, EmptyState, ErrorState, Notice, Pagination, Skeleton, StatusChip, type Column } from '../../../ui'
import { FilterChips, lastPage, useLive, usePageSize } from '../shared'
import { OUTCOMES, TOOL_NAMES } from './rules'
import { useDuration } from './useDuration'

export function ActivityTab() {
  const { t } = useT()
  const [outcome, setOutcome] = useState('')
  const [page, setPage] = useState(1)
  const size = usePageSize()
  const list = useLive(() => agentApi.runs(size, (page - 1) * size, outcome), [page, size, outcome], 30_000)
  const columns = useRunColumns()
  const chips = [{ id: '', label: t('All outcomes') }, ...Object.entries(OUTCOMES).map(([id, o]) => ({ id, label: t(o.label) }))]
  return (
    <div className="agn-stack">
      <Notice tone="info">{t('Message texts are never shown here or kept in this log.')}</Notice>
      <FilterChips label={t('Outcome')} items={chips} value={outcome} onChange={(v) => { setOutcome(v); setPage(1) }} />
      {list.loading && <Card><Skeleton.List rows={6} /></Card>}
      {!list.loading && !list.data && <ErrorState error={list.error} onRetry={list.reload} />}
      {list.data && (
        <DataTable
          caption={t('Activity')}
          columns={columns}
          rows={list.data.items}
          rowKey={(r) => String(r.id)}
          empty={<EmptyState icon={Activity} title={t('No runs yet')}>{t('Each answer the agent gives is listed here.')}</EmptyState>}
          footer={list.data.total > size && <Pagination page={Math.min(page, lastPage(list.data.total, size))} pageSize={size} total={list.data.total} onPage={setPage} />}
        />
      )}
    </div>
  )
}

function useRunColumns(): Column<Run>[] {
  const { t } = useT()
  const duration = useDuration()
  const outcome = (o: Outcome) => OUTCOMES[o] ?? { label: o, tone: 'neutral' as const }
  return [
    {
      key: 'person', primary: true, header: t('Person'), cell: (r) => (
        <span className="agn-who">
          <b dir="auto">{r.person.name || r.person.id}</b>
          {r.person.name && <bdi className="agn-sub" dir="ltr">{r.person.id}</bdi>}
        </span>
      ),
    },
    { key: 'outcome', status: true, header: t('Outcome'), cell: (r) => <StatusChip tone={outcome(r.outcome).tone}>{t(outcome(r.outcome).label)}</StatusChip> },
    { key: 'place', header: t('Place'), cell: (r) => (r.group ? <bdi dir="auto">{r.group.title}</bdi> : t('Private chat')) },
    { key: 'at', header: t('Time'), nowrap: true, cell: (r) => <DateText iso={r.at} /> },
    { key: 'ms', header: t('Duration'), nowrap: true, cell: (r) => duration(r.ms) },
    { key: 'tools', header: t('Tools used'), cell: (r) => (r.tools.length ? r.tools.map((x) => t(TOOL_NAMES[x] ?? x)).join(t(', ')) : '—') },
    { key: 'steps', header: t('Model calls'), align: 'end', cell: (r) => n(r.steps) },
    { key: 'tokens', header: t('Tokens'), align: 'end', cell: (r) => n(r.tokens) },
    { key: 'error', header: t('Error'), cell: (r) => (r.error ? <bdi className="agn-error" dir="ltr">{r.error}</bdi> : '—') },
  ]
}
