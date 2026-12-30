export const AGENT = '/admin/agent'

export const TABS = {
  '': 'Status',
  providers: 'AI services',
  personality: 'Personality',
  tools: 'Tools and limits',
  groups: 'Groups',
  people: 'People',
  knowledge: 'Knowledge',
  learned: 'Learned answers',
  activity: 'Activity',
} as const

export type AgentTab = keyof typeof TABS
export type AgentRoute = { tab: AgentTab; id?: string }

const isTab = (s: string): s is AgentTab => s in TABS

// agentRoute reads an app route; null when it is not one of the agent's pages.
export function agentRoute(route: string): AgentRoute | null {
  if (route !== AGENT && !route.startsWith(AGENT + '/')) return null
  const [tab = '', id] = route.slice(AGENT.length + 1).split('/')
  if (!isTab(tab)) return { tab: '' }
  return id && (tab === 'groups' || tab === 'knowledge' || tab === 'people') && /^-?[0-9]+$/.test(id) ? { tab, id } : { tab }
}
