import { useState } from 'react'
import { Brain } from 'lucide-react'
import type { AgentSettings } from '../../../agentApi'
import { agentLearned, type Learned, type LearnedFilter, type LearnedPage } from '../../../agentLearnedApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Button, Card, Confirm, DataTable, DateText, EmptyState, ErrorState, Pagination, SearchBox, Skeleton, type Column } from '../../../ui'
import { ActionMenu, FilterChips, lastPage, useFail, useLive, usePageSize } from '../shared'
import { LearnedDialog } from './LearnedDialog'
import { LearnedKeeping, LearnedCounts } from './LearnedTop'
import { CLASS_NAMES, wordingOf } from './learnedWords'
import { SaveBar } from './SaveBar'
import type { SettingsState } from './useSettings'

export function LearnedTab({ settings, draft }: { settings: SettingsState; draft: AgentSettings }) {
  const [filter, setFilter] = useState<LearnedFilter>({ q: '', class: '' })
  const [page, setPage] = useState(1)
  const size = usePageSize()
  const list = useLive(() => agentLearned.list(filter, size, (page - 1) * size), [filter, page, size])
  const narrow = (patch: Partial<LearnedFilter>) => {
    setFilter({ ...filter, ...patch })
    setPage(1)
  }
  const { t } = useT()
  const chips = [{ id: '', label: t('All') }, ...Object.entries(CLASS_NAMES).map(([id, label]) => ({ id, label: t(label) }))]
  return (
    <div className="agn-stack">
      {list.data && <LearnedCounts today={list.data.today} month={list.data.days30} />}
      <LearnedKeeping settings={settings} draft={draft} />
      <SaveBar state={settings} />
      <div className="agn-filters">
        <SearchBox value={filter.q} onSearch={(q) => narrow({ q })} label={t('Search learned answers')} placeholder={t('Question or answer')} />
        <FilterChips label={t('Kind')} items={chips} value={filter.class} onChange={(c) => narrow({ class: c })} />
      </div>
      {list.loading && <Card><Skeleton.List rows={5} /></Card>}
      {!list.loading && !list.data && <ErrorState error={list.error} onRetry={list.reload} />}
      {list.data && <List data={list.data} page={Math.min(page, lastPage(list.data.total, size))} size={size} onPage={setPage} filtered={!!(filter.q || filter.class)} reload={list.reload} />}
    </div>
  )
}

function useColumns(): Column<Learned>[] {
  const { t } = useT()
  return [
    {
      key: 'said', primary: true, header: t('When someone says'), cell: (e) => (
        <span className="agn-who">
          <b dir="auto">{wordingOf(e, t)}</b>
          <span className="agn-sub agn-clip" dir="auto">{e.rude > 0 ? e.steps[0]?.[0] : e.answers[0]}</span>
        </span>
      ),
    },
    { key: 'class', header: t('Kind'), cell: (e) => t(e.rude > 0 ? 'Rudeness' : CLASS_NAMES[e.class] ?? e.class) },
    { key: 'answers', header: t('Ready answers'), align: 'end', cell: (e) => n(e.rude > 0 ? e.steps.reduce((sum, s) => sum + s.length, 0) : e.answers.length) },
    { key: 'uses', header: t('Times used'), align: 'end', cell: (e) => n(e.uses) },
    { key: 'last', header: t('Last used'), nowrap: true, cell: (e) => <DateText iso={e.last_used} /> },
  ]
}

type ListProps = { data: LearnedPage; page: number; size: number; onPage: (p: number) => void; filtered: boolean; reload: () => void }

function List({ data, page, size, onPage, filtered, reload }: ListProps) {
  const { t } = useT()
  const columns = useColumns()
  const fail = useFail()
  const [editing, setEditing] = useState<Learned | null>(null)
  const [removing, setRemoving] = useState<Learned | 'all' | null>(null)
  const [busy, setBusy] = useState(false)
  const remove = async () => {
    if (!removing) return
    setBusy(true)
    try {
      await (removing === 'all' ? agentLearned.removeAll() : agentLearned.remove(removing.id))
      reload()
    } catch (e) {
      fail(e)
    }
    setBusy(false)
    setRemoving(null)
  }
  return (
    <>
      <DataTable
        caption={t('Learned answers')}
        columns={columns}
        rows={data.items}
        rowKey={(e) => String(e.id)}
        actions={(e) => (
          <ActionMenu
            label={t('Actions for {who}', { who: wordingOf(e, t) })}
            items={[
              { key: 'edit', label: t('Edit answers'), onSelect: () => setEditing(e) },
              { key: 'delete', label: t('Delete'), danger: true, onSelect: () => setRemoving(e) },
            ]}
          />
        )}
        empty={<EmptyState icon={Brain} title={t(filtered ? 'Nothing matches.' : 'Nothing has been learned yet.')}>{filtered ? null : t('After a question is answered once, ready answers for it appear here.')}</EmptyState>}
        footer={data.total > size && <Pagination page={page} pageSize={size} total={data.total} onPage={onPage} />}
      />
      {data.total > 0 && <div><Button size="sm" variant="ghost" onClick={() => setRemoving('all')}>{t('Delete everything learned')}</Button></div>}
      {editing && <LearnedDialog key={editing.id} entry={editing} onClose={() => setEditing(null)} onSaved={() => { setEditing(null); reload() }} />}
      <Confirm
        open={removing !== null}
        title={t(removing === 'all' ? 'Delete everything it learned?' : 'Delete this learned answer?')}
        consequence={t(removing === 'all' ? 'All ready answers are deleted and the AI service is asked again. This cannot be undone.' : 'The next time it is said, the AI service is asked again.')}
        confirmLabel={t('Delete')}
        busy={busy}
        onConfirm={() => void remove()}
        onClose={() => setRemoving(null)}
      />
    </>
  )
}
