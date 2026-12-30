// Ads reports by id (panel/internal/hub/adreports.go). Shapes mirror
// platform-contracts/ads/v1/reports.go.
import { call } from './api'

export type ReportRow = { id: string; label: string; campaign: number; instance?: string; run: number; kind: 'join' | 'view'; state: 'running' | 'waiting' | 'ended'; end_reason?: string; started_at: string }
export type ReportList = { items: ReportRow[]; total: number }
export type Gap = { valid_until: string; found_at: string; by_user?: string; returned_at: string | null; closed_at: string | null; total: number; done: number }
export type ReportDay = { day: string; views: number; joined: number; left: number }
export type ReportPost = { state: string; reason?: string; chat: string; text: string; photo?: string; link?: string; planned_at: string; sent_at: string | null; removed_at: string | null; expires_at: string; sends: number; seconds: number; remaining_seconds: number; lost_at: string | null }
export type Report = {
  id: string
  label: string
  campaign: number
  instance?: string
  kind: 'join' | 'view'
  run: number
  closed: boolean
  state: 'running' | 'waiting' | 'ended'
  end_reason?: string
  shared: boolean
  can_share: boolean
  share_url?: string
  outage?: Gap
  gaps?: Gap[]
  times?: { started_at: string; counted_from: string; ended_at: string | null; start_at: string | null; end_at: string | null }
  viewers?: number
  joined?: number
  still_in?: number
  left?: number
  remaining?: { members: number | null; viewers: number | null }
  chart?: ReportDay[]
  users: boolean
  unavailable?: string[]
  post?: ReportPost
  parts: ReportRow[]
}
export type Stay = { user_id: number; joined_at: string; left_at: string | null; left_approx?: boolean; seconds: number; source: string; void?: string; in: boolean }
export type Stays = { items: Stay[]; total: number }
export type Limits = { max_members: number; max_viewers: number; start_at: string | null; end_at: string | null; ended_at: string | null; end_reason?: string; report_id?: string }

export const PAGE = 50

export function reportsApi(admin: boolean) {
  const base = admin ? '/api/admin/ads' : '/api/ads'
  const one = (id: string) => `${base}/reports/${encodeURIComponent(id)}`
  return {
    list: (q: string, offset: number, instance?: string, campaign?: string) => {
      const p = new URLSearchParams({ q, offset: String(offset), campaign: campaign ?? '' })
      return call<ReportList>('GET', (instance ? `/api/instances/${encodeURIComponent(instance)}/reports` : base + '/reports') + '?' + p)
    },
    get: (id: string) => call<Report>('GET', one(id)),
    share: (id: string, on: boolean) => call<Report>('PUT', one(id) + '/share', { on }),
    limits: (id: string) => call<Limits>('GET', one(id) + '/limits'),
    saveLimits: (id: string, l: Limits) => call<Limits>('PUT', one(id) + '/limits', l),
    users: (id: string, q: string, offset: number, all = false) =>
      call<Stays>('GET', one(id) + '/users?' + new URLSearchParams({ q, offset: String(offset), all: all ? '1' : '' })),
    sections: () => call<{ hidden: string[] }>('GET', '/api/admin/ads/report-sections'),
    saveSections: (hidden: string[]) => call<{ hidden: string[] }>('PUT', '/api/admin/ads/report-sections', { hidden }),
  }
}
