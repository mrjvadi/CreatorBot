// The agent's knowledge bank (nilagent/API-2.md, "Knowledge").
import { agent, paged, type Page } from './agentApi'

export const KINDS = ['fact', 'person', 'place', 'company', 'product', 'software', 'howto', 'event', 'sport', 'law', 'health', 'definition', 'claim', 'news', 'weather', 'schedule'] as const
export type Verdict = '' | 'true' | 'false' | 'partly' | 'unproven' | 'not_yet' | 'opinion'
export type Source = { url: string; title: string; publisher: string; date: string; quote: string }
export type Entry = {
  id: number
  kind: string
  subject: string
  question: string
  answer: string
  lang: string
  verdict: Verdict
  correct_text: string
  sources: Source[]
  confidence: number
  learned_at: string
  checked_at: string
  expires_at: string
  changed_at: string | null
  hits: number
  locked: boolean
  /** what a shared answer is found by; absent before version 4 */
  topic?: string
  keywords?: string[]
}
export type EntryDetail = Entry & { history: { answer: string; verdict: Verdict; checked_at: string }[] }
export type EntryChange = Partial<Pick<Entry, 'answer' | 'verdict' | 'correct_text' | 'locked' | 'topic' | 'keywords'>>
export type KnowledgePage = Page<Entry> & { today: { answered: number; learned: number; refreshed: number } }
export type KnowledgeFilter = { q: string; kind: string; age: string }

export const agentKnowledge = {
  list: (f: KnowledgeFilter, limit: number, offset: number) => {
    const extra = Object.entries(f).filter(([, v]) => v).map(([k, v]) => `&${k}=${encodeURIComponent(v)}`).join('')
    return agent<KnowledgePage>('GET', '/knowledge' + paged(limit, offset) + extra)
  },
  get: (id: string) => agent<EntryDetail>('GET', `/knowledge/${encodeURIComponent(id)}`),
  change: (id: number, change: EntryChange) => agent<Entry>('PUT', `/knowledge/${id}`, change),
  remove: (id: number) => agent<unknown>('DELETE', `/knowledge/${id}`),
  refresh: (id: number) => agent<Entry>('POST', `/knowledge/${id}/refresh`),
}
