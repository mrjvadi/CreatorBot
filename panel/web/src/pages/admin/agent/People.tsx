import { useState } from 'react'
import { Users } from 'lucide-react'
import { agentApi, type AccessMode, type AgentSettings, type Person } from '../../../agentApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Card, CardHeader, Confirm, DataTable, DateText, EmptyState, ErrorState, Field, Pagination, Select, Skeleton, StatusChip, useToast, type Column } from '../../../ui'
import { ActionMenu, lastPage, useFail, useLive, usePageSize } from '../shared'
import { AddPerson } from './AddPerson'
import { useMemoryColumns } from './memoryColumns'
import { useFieldText } from './fieldText'
import { NumberField } from './NumberField'
import { AGENT } from './route'
import { SaveBar } from './SaveBar'
import type { SettingsState } from './useSettings'

const MODES: [AccessMode, string][] = [['owner', 'Only platform admins'], ['list', 'Admins and the people on the list'], ['everyone', 'Everyone']]

type Props = { settings: SettingsState; draft: AgentSettings }

export function PeopleTab({ settings, draft }: Props) {
  const [page, setPage] = useState(1)
  const size = usePageSize()
  const list = useLive(() => agentApi.people(size, (page - 1) * size), [page, size])
  return (
    <div className="agn-stack">
      <div className="agn-cols">
        <Access settings={settings} draft={draft} />
        <AddPerson onAdded={list.reload} />
      </div>
      <SaveBar state={settings} />
      {list.loading && <Card><Skeleton.List rows={5} /></Card>}
      {!list.loading && !list.data && <ErrorState error={list.error} onRetry={list.reload} />}
      {list.data && <PeopleList people={list.data.items} total={list.data.total} page={Math.min(page, lastPage(list.data.total, size))} size={size} onPage={setPage} reload={list.reload} />}
    </div>
  )
}

function Access({ settings, draft }: Props) {
  const { t } = useT()
  const error = useFieldText(settings.fields)
  const access = draft.access
  return (
    <Card as="section">
      <CardHeader title={t('Who may use it')} />
      <Field label={t('Access')} hint={t('The list of allowed people only counts in the mode “Admins and the people on the list”.')} error={error('mode')}>
        <Select value={access.mode} onChange={(e) => settings.edit({ access: { ...access, mode: e.target.value as AccessMode } })}>
          {MODES.map(([id, label]) => <option key={id} value={id}>{t(label)}</option>)}
        </Select>
      </Field>
      <NumberField label={t('Questions per person per day')} hint={t('0 means no limit. Admins have no limit.')} error={error('daily_limit')}
        value={access.daily_limit} onChange={(daily_limit) => settings.edit({ access: { ...access, daily_limit } })} />
      <NumberField label={t('Questions per person every five hours')} hint={t('Shared across private chat and all groups. Resets five hours after the first question. 0 means no limit; admins are exempt.')} error={error('five_hour_limit')}
        value={access.five_hour_limit ?? 0} onChange={(five_hour_limit) => settings.edit({ access: { ...access, five_hour_limit } })} />
    </Card>
  )
}

const who = (p: Person) => p.name || (p.username ? '@' + p.username : String(p.id))

// The memory columns show only when the service sends it.
function usePersonColumns(people: Person[]): Column<Person>[] {
  const { t } = useT()
  const memory = useMemoryColumns()
  const base: Column<Person>[] = [
    {
      key: 'person', primary: true, header: t('Person'), cell: (p) => (
        <span className="agn-who">
          <b dir="auto">{who(p)}</b>
          <bdi className="agn-sub" dir="ltr">{p.id}{p.username ? ' · @' + p.username : ''}</bdi>
        </span>
      ),
    },
    {
      key: 'state', status: true, header: t('State'), cell: (p) =>
        p.blocked ? <StatusChip tone="danger">{t('Blocked')}</StatusChip>
          : p.allowed ? <StatusChip tone="ok">{t('Allowed')}</StatusChip>
            : <StatusChip>{t('Not on the list')}</StatusChip>,
    },
    { key: 'answers', header: t('Answers'), align: 'end', cell: (p) => n(p.answers) },
    { key: 'last', header: t('Last message'), nowrap: true, cell: (p) => <DateText iso={p.last_seen} /> },
  ]
  return people.some((p) => p.knows) ? [...base, ...memory] : base
}

type ListProps = { people: Person[]; total: number; page: number; size: number; onPage: (p: number) => void; reload: () => void }

function PeopleList({ people, total, page, size, onPage, reload }: ListProps) {
  const { t } = useT()
  const columns = usePersonColumns(people)
  const { busy, erasing, setErasing, change, erase } = usePersonActions(reload)
  const actions = (p: Person) => (
    <ActionMenu
      label={t('Actions for {who}', { who: who(p) })}
      items={[
        { key: 'allow', label: t(p.allowed ? 'Remove permission' : 'Allow'), disabled: busy, onSelect: () => void change(p.id, { allowed: !p.allowed }) },
        { key: 'block', label: t(p.blocked ? 'Unblock' : 'Block'), disabled: busy, onSelect: () => void change(p.id, { blocked: !p.blocked }) },
        { key: 'erase', label: t('Erase data'), danger: true, disabled: busy, onSelect: () => setErasing(p) },
      ]}
    />
  )
  return (
    <>
      <DataTable
        caption={t('People')}
        columns={columns}
        rows={people}
        rowKey={(p) => String(p.id)}
        href={(p) => `${AGENT}/people/${p.id}`}
        actions={actions}
        empty={<EmptyState icon={Users} title={t('Nobody yet')}>{t('People show up here after their first message, or when you add them.')}</EmptyState>}
        footer={total > size && <Pagination page={page} pageSize={size} total={total} onPage={onPage} />}
      />
      <Confirm
        open={erasing !== null}
        title={t('Erase this person’s data?')}
        consequence={erasing ? t('The conversation, memories, reminders and anything learned about {who} are deleted. This cannot be undone.', { who: who(erasing) }) : ''}
        confirmLabel={t('Erase data')}
        danger
        busy={busy}
        onConfirm={() => void erase()}
        onClose={() => setErasing(null)}
      />
    </>
  )
}

function usePersonActions(reload: () => void) {
  const { t } = useT()
  const fail = useFail()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  const [erasing, setErasing] = useState<Person | null>(null)
  const run = async (write: () => Promise<unknown>, done: string) => {
    setBusy(true)
    try {
      await write()
      toast('ok', t(done))
      reload()
    } catch (e) {
      fail(e)
    }
    setBusy(false)
    setErasing(null)
  }
  const change = (id: number, patch: { allowed?: boolean; blocked?: boolean }) => run(() => agentApi.setPerson(id, patch), 'Saved')
  const erase = () => (erasing ? run(() => agentApi.erasePerson(erasing.id), 'Data erased') : Promise.resolve())
  return { busy, erasing, setErasing, change, erase }
}
