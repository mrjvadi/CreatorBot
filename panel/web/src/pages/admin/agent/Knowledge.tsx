import { useState } from 'react'
import { BookOpen } from 'lucide-react'
import type { AgentSettings } from '../../../agentApi'
import { agentKnowledge, KINDS, type Entry, type KnowledgeFilter, type KnowledgePage } from '../../../agentKnowledgeApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Card, CardHeader, DataTable, DateText, EmptyState, ErrorState, Pagination, SearchBox, Select, Skeleton, Stat, StatusChip, Switch, type Column } from '../../../ui'
import { lastPage, useLive, usePageSize } from '../shared'
import { useFieldText } from './fieldText'
import { KIND_LABELS, VERDICTS } from './knowledgeWords'
import { NumberField } from './NumberField'
import { AGENT } from './route'
import { SaveBar } from './SaveBar'
import type { SettingsState } from './useSettings'

export function KnowledgeTab({ settings, draft }: { settings: SettingsState; draft: AgentSettings }) {
  const [filter, setFilter] = useState<KnowledgeFilter>({ q: '', kind: '', age: '' })
  const [page, setPage] = useState(1)
  const size = usePageSize()
  const list = useLive(() => agentKnowledge.list(filter, size, (page - 1) * size), [filter, page, size])
  const narrow = (patch: Partial<KnowledgeFilter>) => {
    setFilter({ ...filter, ...patch })
    setPage(1)
  }
  return (
    <div className="agn-stack">
      {list.data && <Today today={list.data.today} />}
      {draft.knowledge && <Keeping settings={settings} knowledge={draft.knowledge} />}
      <SaveBar state={settings} />
      <Filters filter={filter} narrow={narrow} />
      {list.loading && <Card><Skeleton.List rows={5} /></Card>}
      {!list.loading && !list.data && <ErrorState error={list.error} onRetry={list.reload} />}
      {list.data && <Entries data={list.data} page={Math.min(page, lastPage(list.data.total, size))} size={size} onPage={setPage} filtered={!!(filter.q || filter.kind || filter.age)} />}
    </div>
  )
}

function Today({ today }: { today: KnowledgePage['today'] }) {
  const { t } = useT()
  return (
    <div className="tiles agn-tiles">
      <Stat label={t('Answered without the AI today')} value={n(today.answered)} />
      <Stat tone="teal" label={t('Learned today')} value={n(today.learned)} />
      <Stat tone="violet" label={t('Checked again today')} value={n(today.refreshed)} />
    </div>
  )
}

function Keeping({ settings, knowledge }: { settings: SettingsState; knowledge: NonNullable<AgentSettings['knowledge']> }) {
  const { t } = useT()
  const error = useFieldText(settings.fields)
  return (
    <Card as="section">
      <CardHeader title={t('Keeping it up to date')} />
      <div className="agn-pair is-wide">
        <div className="agn-switches">
          <Switch label={t('Check old answers again by itself')} hint={t('At night, the most asked first.')} checked={knowledge.refresh}
            onChange={(refresh) => settings.edit({ knowledge: { ...knowledge, refresh } })} />
        </div>
        <NumberField label={t('Most model calls a day for this')} hint={t('From 0 to 2000.')} error={error('daily_refresh_calls')}
          value={knowledge.daily_refresh_calls} onChange={(daily_refresh_calls) => settings.edit({ knowledge: { ...knowledge, daily_refresh_calls } })} />
      </div>
    </Card>
  )
}

function Filters({ filter, narrow }: { filter: KnowledgeFilter; narrow: (p: Partial<KnowledgeFilter>) => void }) {
  const { t } = useT()
  return (
    <div className="agn-filters">
      <SearchBox value={filter.q} onSearch={(q) => narrow({ q })} label={t('Search the bank')} placeholder={t('Subject or question')} />
      <Select aria-label={t('Kind')} value={filter.kind} onChange={(e) => narrow({ kind: e.target.value })}>
        <option value="">{t('All kinds')}</option>
        {KINDS.map((k) => <option key={k} value={k}>{t(KIND_LABELS[k] ?? k)}</option>)}
      </Select>
      <Select aria-label={t('Age')} value={filter.age} onChange={(e) => narrow({ age: e.target.value })}>
        <option value="">{t('Fresh and old')}</option>
        <option value="fresh">{t('Fresh only')}</option>
        <option value="stale">{t('Needs checking')}</option>
      </Select>
    </div>
  )
}

function useColumns(): Column<Entry>[] {
  const { t } = useT()
  return [
    {
      key: 'subject', primary: true, header: t('Subject'), cell: (e) => (
        <span className="agn-who">
          <b className="agn-clip" dir="auto">{e.subject || e.question}</b>
          {e.subject && <span className="agn-sub agn-clip" dir="auto">{e.question}</span>}
        </span>
      ),
    },
    {
      key: 'verdict', status: true, header: t('State'), cell: (e) => (
        <span className="chips">
          {e.verdict && <StatusChip tone={VERDICTS[e.verdict]?.tone}>{t(VERDICTS[e.verdict]?.label ?? e.verdict)}</StatusChip>}
          {e.locked && <StatusChip tone="info">{t('Locked')}</StatusChip>}
        </span>
      ),
    },
    { key: 'topic', header: t('Topic'), cell: (e) => <bdi className="agn-clip" dir="auto">{e.topic || '—'}</bdi> },
    { key: 'kind', header: t('Kind'), cell: (e) => t(KIND_LABELS[e.kind] ?? e.kind) },
    { key: 'checked', header: t('Last checked'), nowrap: true, cell: (e) => <DateText iso={e.checked_at} /> },
    { key: 'expires', header: t('Good until'), nowrap: true, cell: (e) => <DateText iso={e.expires_at} /> },
    { key: 'hits', header: t('Times given'), align: 'end', cell: (e) => n(e.hits) },
  ]
}

function Entries({ data, page, size, onPage, filtered }: { data: KnowledgePage; page: number; size: number; onPage: (p: number) => void; filtered: boolean }) {
  const { t } = useT()
  const columns = useColumns()
  return (
    <DataTable
      caption={t('Knowledge')}
      columns={columns}
      rows={data.items}
      rowKey={(e) => String(e.id)}
      href={(e) => `${AGENT}/knowledge/${e.id}`}
      empty={<EmptyState icon={BookOpen} title={t(filtered ? 'Nothing matches.' : 'The bank is empty')}>{filtered ? null : t('Answers found on the web are kept here after checking.')}</EmptyState>}
      footer={data.total > size && <Pagination page={page} pageSize={size} total={data.total} onPage={onPage} />}
    />
  )
}
