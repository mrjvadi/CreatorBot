// The agent's groups (nilagent/API-2.md, "Groups").
import { agent, paged, type BotLanguage, type Features, type Page, type Rudeness, type Tone } from './agentApi'

export type GroupState = 'new' | 'approved' | 'blocked'
export type Group = {
  id: number
  title: string
  username: string
  state: GroupState
  present: boolean
  answering: boolean
  joined_at: string
  last_seen: string
  answers: number
  answers_today: number
}
export type GroupSettings = {
  tone: Tone | ''
  /** absent on a service without it; '' is the platform's */
  rudeness?: Rudeness | ''
  character: string
  language: BotLanguage | ''
  aliases: string[]
  topics: string[]
  rules: string
  /** only what this group changes */
  features: Features
  daily_limit: number
  person_daily_limit: number
  context: boolean
  adapt: boolean
}
export type Adapted = { language: string; tone: string; length: string; topics: string[]; updated_at: string }
export type GroupDetail = Group & { settings: GroupSettings; adapted: Adapted | null }
export type GroupChange = { state?: GroupState; settings?: GroupSettings; reset_adapted?: boolean }
export type GroupPage = Page<Group> & { reads_all_messages: boolean }

export const agentGroups = {
  list: (limit: number, offset: number) => agent<GroupPage>('GET', '/groups' + paged(limit, offset)),
  get: (id: string) => agent<GroupDetail>('GET', `/groups/${encodeURIComponent(id)}`),
  change: (id: number, change: GroupChange) => agent<GroupDetail>('PUT', `/groups/${id}`, change),
  forget: (id: number) => agent<unknown>('DELETE', `/groups/${id}`),
}
