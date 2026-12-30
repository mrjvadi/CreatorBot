import { useState } from 'react'
import { MessagesSquare } from 'lucide-react'
import type { AgentSettings, GroupMode } from '../../../agentApi'
import { agentGroups, type Group, type GroupState } from '../../../agentGroupsApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Card, DataTable, DateText, EmptyState, ErrorState, Notice, Pagination, SearchBox, Skeleton, type Column } from '../../../ui'
import { ActionMenu, FilterChips, lastPage, useFail, useLive, usePageSize } from '../shared'
import { GroupAccess } from './GroupAccess'
import { GroupChips, STATES } from './GroupChips'
import { matches } from './groupRules'
import { route } from './groupPath'
import { SaveBar } from './SaveBar'
import type { SettingsState } from './useSettings'

const BATCH = 200
const MOST = 1000

// The list takes no search or filter, so every group is read and narrowed here.
async function everyGroup() {
  const first = await agentGroups.list(BATCH, 0)
  const items = [...first.items]
  while (items.length < Math.min(first.total, MOST)) {
    const next = await agentGroups.list(BATCH, items.length)
    if (next.items.length === 0) break
    items.push(...next.items)
  }
  return { ...first, items }
}

export function GroupsTab({ settings, draft }: { settings: SettingsState; draft: AgentSettings }) {
  const { t } = useT()
  const list = useLive(everyGroup, [])
  const mode: GroupMode | undefined = draft.groups.mode
  return (
    <div className="agn-stack">
      {list.data && (
        <Notice tone="info">
          {t(list.data.reads_all_messages
            ? 'Telegram’s privacy mode is off: the bot receives every message. It keeps only the last 20 of a group, in memory, for context.'
            : 'The bot receives only messages that mention it or reply to it. To call it by name, turn privacy mode off in BotFather.')}
        </Notice>
      )}
      {mode && <GroupAccess settings={settings} draft={draft} />}
      <SaveBar state={settings} />
      {list.loading && <Card><Skeleton.List rows={4} /></Card>}
      {!list.loading && !list.data && <ErrorState error={list.error} onRetry={list.reload} />}
      {list.data && <GroupList groups={list.data.items} total={list.data.total} reload={list.reload} />}
    </div>
  )
}

function useColumns(): Column<Group>[] {
  const { t } = useT()
  return [
    {
      key: 'group', primary: true, header: t('Group'), cell: (g) => (
        <span className="agn-who">
          <b dir="auto">{g.title || g.id}</b>
          <bdi className="agn-sub" dir="ltr">{g.username ? '@' + g.username : g.id}</bdi>
        </span>
      ),
    },
    { key: 'state', status: true, header: t('State'), cell: (g) => <GroupChips group={g} /> },
    { key: 'today', header: t('Answers today'), align: 'end', cell: (g) => n(g.answers_today) },
    { key: 'all', header: t('Answers'), align: 'end', cell: (g) => n(g.answers) },
    { key: 'last', header: t('Last message'), nowrap: true, cell: (g) => <DateText iso={g.last_seen} /> },
  ]
}

function GroupList({ groups, total, reload }: { groups: Group[]; total: number; reload: () => void }) {
  const { t } = useT()
  const size = usePageSize()
  const columns = useColumns()
  const { busy, change } = useStateChange(reload)
  const [q, setQ] = useState('')
  const [only, setOnly] = useState('')
  const [page, setPage] = useState(1)
  const found = groups.filter((g) => (!only || g.state === only) && matches(g, q))
  const shown = Math.min(page, lastPage(found.length, size))
  const chips = [{ id: '', label: t('All') }, ...Object.entries(STATES).map(([id, s]) => ({ id, label: t(s.label) }))]
  return (
    <>
      <div className="agn-filters">
        <SearchBox value={q} onSearch={(v) => { setQ(v); setPage(1) }} label={t('Find a group')} placeholder={t('Name, username or id')} />
        <FilterChips label={t('State')} items={chips} value={only} onChange={(v) => { setOnly(v); setPage(1) }} />
      </div>
      <DataTable
        caption={t('Groups')}
        columns={columns}
        rows={found.slice((shown - 1) * size, shown * size)}
        rowKey={(g) => String(g.id)}
        href={(g) => route(g.id)}
        actions={(g) => (
          <ActionMenu
            label={t('Actions for {who}', { who: g.title || String(g.id) })}
            items={[
              ...(g.state !== 'approved' ? [{ key: 'approve', label: t('Approve'), disabled: busy, onSelect: () => void change(g.id, 'approved') }] : []),
              ...(g.state !== 'blocked' ? [{ key: 'block', label: t('Block'), danger: true, disabled: busy, onSelect: () => void change(g.id, 'blocked') }] : []),
            ]}
          />
        )}
        empty={<EmptyState icon={MessagesSquare} title={t(groups.length ? 'No group matches.' : 'No group yet')}>{groups.length ? null : t('Add the bot to a group and it shows up here.')}</EmptyState>}
        footer={found.length > size && <Pagination page={shown} pageSize={size} total={found.length} onPage={setPage} />}
      />
      {total > groups.length && <p className="agn-sub">{t('Only the first {n} groups are listed and searched.', { n: n(groups.length) })}</p>}
    </>
  )
}

function useStateChange(reload: () => void) {
  const fail = useFail()
  const [busy, setBusy] = useState(false)
  const change = async (id: number, state: GroupState) => {
    setBusy(true)
    try {
      await agentGroups.change(id, { state })
      reload()
    } catch (e) {
      fail(e)
    }
    setBusy(false)
  }
  return { busy, change }
}
