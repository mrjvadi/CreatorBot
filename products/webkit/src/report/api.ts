// The report routes of kit/runreport.

import type { Call } from '../api'

export type Limits = { max_members: number; max_viewers: number; start_at: string | null; end_at: string | null }
export type RunState = 'running' | 'waiting' | 'ended'
export type RunSummary = { id: string; subject: string; label: string; state: RunState; end_reason?: string; started_at?: string; viewers?: number; joined?: number; valid_until?: string }
export type Gap = { valid_until: string; found_at: string; by_user?: number; returned_at: string | null; closed_at: string | null; total: number; done: number }
export type Day = { day: string; views: number; joined: number; left: number }
/** One send of a banner; an absent time is not known or hidden. */
export type Post = {
  banner: string
  chat: string
  scheduled_at?: string
  sent_at?: string
  ended_at?: string
  deleted?: boolean
  seconds?: number
  approx?: boolean
  remaining?: number
  messages: number
  link?: string
  status: 'live' | 'finished' | 'manual' | 'not_sent' | 'bot_left'
  text?: string
}
export type Part = { id: string; label: string; joined?: number }
export type Report = {
  id: string
  label: string
  state: RunState
  end_reason?: string
  shared: boolean
  outage?: Gap
  gaps?: Gap[]
  times?: { started_at: string; counted_from: string; ended_at: string | null; start_at: string | null; end_at: string | null }
  viewers?: number
  shows?: number
  joined?: number
  still_in?: number
  left?: number
  remaining?: { members: number | null; viewers: number | null }
  chart?: Day[]
  users: boolean
  unavailable?: string[]
  /** Sections missing only until a connected bot is updated, and sections counted by the updated bots only. */
  needs_update?: string[]
  partial?: string[]
  /** Events that could not be recorded; checking while a re-check repairs them. */
  lost?: { events: number; at: string; checking: boolean }
  /** The bot link that opens the shared report; absent when the username is unknown. */
  share_url?: string
  /** The figures come from the product's own records. */
  external?: boolean
  posts?: Post[]
  sends?: number
  parts?: Part[]
}
export type Stay = { user_id: number; joined_at?: string; left_at?: string; left_approx?: boolean; left_in_gap?: boolean; seconds?: number; approx?: boolean; source: string; in: boolean }
export type Section = { key: string; on: boolean }

const enc = encodeURIComponent

export function createReportApi(call: Call) {
  return {
    runs: (offset = 0) => call<{ items: RunSummary[]; total: number }>('GET', `api/runs?offset=${offset}`),
    report: (id: string) => call<Report>('GET', `api/runs/${enc(id)}`),
    users: (id: string, q: string, offset: number) => call<{ items: Stay[]; total: number }>('GET', `api/runs/${enc(id)}/users?q=${enc(q)}&offset=${offset}`),
    share: (id: string, shared: boolean) => call<{ shared: boolean }>('PUT', `api/runs/${enc(id)}/share`, { shared }),
    limits: (subject: string) => call<{ run_id: string; limits: Limits }>('GET', `api/limits?subject=${enc(subject)}`),
    setLimits: (subject: string, l: Limits) => call<{ run_id: string; limits: Limits }>('PUT', `api/limits?subject=${enc(subject)}`, l),
    restart: (subject: string) => call<{ run_id: string; limits: Limits }>('POST', `api/limits/restart?subject=${enc(subject)}`),
    sections: () => call<{ items: Section[] }>('GET', 'api/report-settings'),
    setSection: (key: string, on: boolean) => call<{ items: Section[] }>('PUT', `api/report-settings/${enc(key)}`, { value: on ? '1' : '0' }),
  }
}

export type ReportApi = ReturnType<typeof createReportApi>
