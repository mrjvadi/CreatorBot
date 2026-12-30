import { Bot as BotIcon, Construction } from 'lucide-react'
import { AGENT_OFF } from '../../../agentApi'
import { agentGroups } from '../../../agentGroupsApi'
import { agentKnowledge } from '../../../agentKnowledgeApi'
import { agentLearned } from '../../../agentLearnedApi'
import { agentProviders } from '../../../agentProvidersApi'
import { useT } from '../../../i18n'
import { Button, Card, Confirm, EmptyState, ErrorState, NavTabs, PageHeader, Skeleton } from '../../../ui'
import { ActivityTab } from './Activity'
import { EntryPage } from './Entry'
import { GroupPage } from './Group'
import { GroupsTab } from './Groups'
import { KnowledgeTab } from './Knowledge'
import { LearnedTab } from './Learned'
import { OverviewTab } from './Overview'
import { PeopleTab } from './People'
import { PersonalityTab } from './Personality'
import { PersonPage } from './Person'
import { ProvidersTab } from './Providers'
import { SaveBar } from './SaveBar'
import { ToolsTab } from './Tools'
import { useAvailable, type Availability } from './useAvailable'
import { useLeaveGuard } from './useLeaveGuard'
import { useSettings, type SettingsState } from './useSettings'
import { AGENT, TABS, type AgentRoute } from './route'
import '../../../styles/pages/agent.css'

export function AgentPage({ tab, id }: AgentRoute) {
  const { t } = useT()
  const settings = useSettings()
  const guard = useLeaveGuard(settings.dirty, AGENT)
  const has: Record<string, Availability> = {
    groups: useAvailable(() => agentGroups.list(1, 0)),
    knowledge: useAvailable(() => agentKnowledge.list({ q: '', kind: '', age: '' }, 1, 0)),
    providers: useAvailable(agentProviders.list),
    learned: useAvailable(() => agentLearned.list({ q: '', class: '' }, 1, 0)),
  }
  const items = Object.entries(TABS)
    .filter(([key]) => !has[key] || has[key] === 'yes' || (key === tab && has[key] === 'unknown'))
    .map(([key, label]) => ({ to: key ? `${AGENT}/${key}` : AGENT, label: t(label), active: key === tab }))
  return (
    <>
      <PageHeader title={t('Telegram agent')} />
      <NavTabs label={t('Telegram agent')} items={items} />
      {has[tab] === 'no' ? <NotYet /> : <Body tab={tab} id={id} settings={settings} />}
      <Confirm
        open={guard.leavingTo !== null}
        title={t('Leave without saving?')}
        consequence={t('Your changes to the agent have not been saved.')}
        confirmLabel={t('Leave')}
        danger
        onConfirm={guard.leave}
        onClose={guard.stay}
      />
    </>
  )
}

function NotYet() {
  const { t } = useT()
  return (
    <Card>
      <EmptyState icon={Construction} title={t('This part is not in the running agent yet')}>
        {t('It appears here by itself once the agent service is updated.')}
      </EmptyState>
    </Card>
  )
}

function Body({ tab, id, settings }: AgentRoute & { settings: SettingsState }) {
  const { t } = useT()
  const { draft, error, reload } = settings
  if (error === AGENT_OFF) {
    return (
      <Card>
        <EmptyState icon={BotIcon} title={t('The agent is not set up')} action={<Button variant="secondary" onClick={reload}>{t('Try again')}</Button>}>
          {t('Set NILAGENT_ADMIN_URL on the panel once the agent service is running, then open this page again.')}
        </EmptyState>
      </Card>
    )
  }
  // These read their own data and stay usable when the settings do not load.
  if (tab === 'activity') return <ActivityTab />
  if (tab === '') return <OverviewTab settings={settings} />
  if (tab === 'knowledge' && id) return <EntryPage key={id} id={id} />
  if (tab === 'people' && id) return <PersonPage key={id} id={id} />
  if (tab === 'providers') return <ProvidersTab model={settings.saved?.model} />
  if (error) return <ErrorState error={error} onRetry={reload} />
  if (!draft) return <Skeleton.Page />
  if (tab === 'people') return <PeopleTab settings={settings} draft={draft} />
  if (tab === 'knowledge') return <KnowledgeTab settings={settings} draft={draft} />
  if (tab === 'learned') return <LearnedTab settings={settings} draft={draft} />
  if (tab === 'groups') return id ? <GroupPage key={id} id={id} global={settings.saved?.features ?? {}} /> : <GroupsTab settings={settings} draft={draft} />
  return (
    <>
      {tab === 'personality' ? <PersonalityTab settings={settings} draft={draft} /> : <ToolsTab settings={settings} draft={draft} />}
      <SaveBar state={settings} />
    </>
  )
}
