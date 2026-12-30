// What the agent learned and answers from memory (nilagent/API-3.md).
import { agent, paged } from './agentApi'

export type LearnedClass = 'talk' | 'live'
export type Learned = {
  id: number
  class: LearnedClass
  intent: string
  answers: string[]
  /** three lists for a rude entry: first time, again, last */
  steps: string[][]
  rude: number
  tool: string
  phrases: string[]
  uses: number
  last_used: string
  created_at: string
  expires_at: string | null
}
export type LearnedNumbers = { answered_from_memory: number; learning_calls: number; model_calls: number; probes: number }
export type LearnedPage = { total: number; items: Learned[]; today: LearnedNumbers; days30: LearnedNumbers }
export type LearnedFilter = { q: string; class: string }
export type LearnedChange = { answers?: string[]; steps?: string[][] }

export const agentLearned = {
  list: (f: LearnedFilter, limit: number, offset: number) => {
    const extra = Object.entries(f).filter(([, v]) => v).map(([k, v]) => `&${k}=${encodeURIComponent(v)}`).join('')
    return agent<LearnedPage>('GET', '/learned' + paged(limit, offset) + extra)
  },
  change: (id: number, change: LearnedChange) => agent<unknown>('PUT', `/learned/${id}`, change),
  remove: (id: number) => agent<unknown>('DELETE', `/learned/${id}`),
  removeAll: () => agent<unknown>('DELETE', '/learned'),
}
