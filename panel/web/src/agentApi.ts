// The platform's Telegram agent through the hub (nilagent/SPEC.md, "HTTP API").
import { ApiError, call } from './api'

export type Check = { ok: boolean; ms?: number; error?: string; checked_at?: string }
export type AgentStatus = {
  bot: { username?: string; ok: boolean; error?: string; reads_all_messages?: boolean }
  /** absent on a service without market prices */
  prices?: Check
  model: Check & { id?: string }
  search: Check
  browser: Check
  today: { people: number; answers: number; failed: number; avg_ms: number }
  week: { day: string; answers: number; failed: number }[]
  active: boolean
  /** since when the model's quota is used up; absent or null when it is not */
  model_limited_since?: string | null
}

export type Rudeness = 'calm' | 'witty' | 'sharp'
export type Downloads = { max_mb: number; guest_downloads: boolean; guest_links: boolean; guest_max_mb: number; daily_limit: number; link_days: number }
export type Tone = 'friendly' | 'formal' | 'witty' | 'brief'
export type BotLanguage = 'auto' | 'fa' | 'en'
export type AccessMode = 'owner' | 'list' | 'everyone'
export type GroupMode = 'off' | 'approved' | 'all'
/** the switches the service sent; which ones exist depends on its version */
export type Features = Record<string, boolean>
export type Persona = { rules?: string; learning_guide?: string; review_guide?: string; name: string; character: string; tone: Tone; language: BotLanguage; greeting: string; rudeness?: Rudeness }
export type AgentSettings = {
  version: number
  active: boolean
  model: string
  persona: Persona
  access: { mode: AccessMode; daily_limit: number; five_hour_limit?: number }
  /** mode is absent on a version 1 service */
  groups: { mode?: GroupMode; enabled: boolean; chat_ids: number[]; daily_limit?: number }
  features: Features
  limits: { max_steps: number; history_days: number; daily_learning?: number }
  downloads?: Downloads
  knowledge?: { refresh: boolean; daily_refresh_calls: number }
}

export type TryAnswer = { answer: string; sources: { title: string; url: string }[]; tools: string[]; ms: number }
export type Person = {
  id: number
  name?: string
  username?: string
  first_seen?: string
  last_seen?: string
  answers: number
  allowed: boolean
  blocked: boolean
  /** how many facts of each kind are known; their values never leave the service */
  knows?: Record<string, number>
  learning?: boolean
  brief?: { on: boolean; hour: number }
}
export type Outcome = 'ok' | 'failed' | 'stopped' | 'limited'
export type Run = {
  id: number
  person: { id: number; name?: string }
  at: string
  ms: number
  steps: number
  tools: string[]
  tokens: number
  outcome: Outcome
  error?: string
  group?: { id: number; title: string } | null
}
export type Page<T> = { items: T[]; total: number }

export const AGENT_OFF = 'the agent is not configured'

// A hub without the agent answers 503; the pages say so instead of failing.
export const agent = <T>(method: string, path: string, body?: unknown): Promise<T> =>
  call<T>(method, '/api/admin/agent' + path, body).catch((e: unknown) => {
    if (e instanceof ApiError && e.status === 503 && e.message === AGENT_OFF) throw new Error(AGENT_OFF)
    throw e
  })

export const paged = (limit: number, offset: number) => `?limit=${limit}&offset=${offset}`

export const agentApi = {
  status: () => agent<AgentStatus>('GET', '/status'),
  check: () => agent<unknown>('POST', '/check'),
  settings: () => agent<AgentSettings>('GET', '/settings'),
  saveSettings: (s: AgentSettings) => agent<unknown>('PUT', '/settings', s),
  models: () => agent<{ items: { id: string }[] }>('GET', '/models'),
  ask: (message: string) => agent<TryAnswer>('POST', '/try', { message }),
  people: (limit: number, offset: number) => agent<Page<Person>>('GET', '/people' + paged(limit, offset)),
  setPerson: (id: number, patch: { allowed?: boolean; blocked?: boolean; name?: string }) => agent<unknown>('PUT', `/people/${id}`, patch),
  erasePerson: (id: number) => agent<unknown>('DELETE', `/people/${id}/data`),
  runs: (limit: number, offset: number, outcome: string) =>
    agent<Page<Run>>('GET', '/runs' + paged(limit, offset) + (outcome ? `&outcome=${outcome}` : '')),
}
