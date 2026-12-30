// What people asked the agent to always do (nilagent/API-3.md).
import { agent } from './agentApi'

export type RequestKind = 'call_me' | 'reply' | 'react' | 'style' | 'habit'
export type RequestFields = {
  direction?: boolean
  on?: string
  length?: string
  tone?: string
  emoji?: string
  rich?: boolean
  language?: string
}
export type StandingRequest = {
  id: number
  kind: RequestKind
  trigger: string
  action: string
  fields: RequestFields
  created_by: number
  created_at: string
}
export type RequestScope = 'groups' | 'people'

export const agentRequests = {
  list: (scope: RequestScope, id: number) => agent<{ max: number; items: StandingRequest[] }>('GET', `/${scope}/${id}/requests`),
  remove: (scope: RequestScope, id: number, rid: number) => agent<unknown>('DELETE', `/${scope}/${id}/requests/${rid}`),
}
