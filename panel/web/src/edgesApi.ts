import { call } from './api'

export type EdgeState = 'waiting' | 'connecting' | 'connected' | 'not_answering' | 'paused' | 'draining'

export type EdgeServer = {
  id: string
  name: string
  place: string
  address: string
  state: EdgeState
  sub_in: boolean
  requests_out: boolean
  paused: boolean
  draining: boolean
  version?: string
  rtt_ms?: number
  last_seen?: string
  created_at: string
  sub_requests: number
  sub_bytes: number
  panel_requests: number
  bots: number
  /** The address panels see, when it is not the server's own. */
  egress_ip?: string
  command?: string
  inbox?: EdgeInbox
}

/** Payment calls an edge keeps for bots that did not answer. */
export type EdgeInbox = {
  waiting: number
  oldest?: string
  oldest_host?: string
  delivered: number
  given_up: number
  last_given_up?: string
  last_given_up_host?: string
}

export type EdgeSettings = { base_domain: string; domains_on: boolean; image: string; acme_email: string; main_key?: string; requests_out_on: boolean; requests_out_ready: boolean }
export type EdgeRecord = { name: string; type: string; want: string[]; seen: string[]; state: 'ok' | 'missing' | 'wrong' | 'unknown' }
export type EdgeFleet = { items: EdgeServer[]; settings: EdgeSettings; records: EdgeRecord[]; bots: number; outgoing: { through: number; pending: number; too_old: number } }

const at = (id: string) => `/api/admin/edges/${encodeURIComponent(id)}`

export const edgesApi = {
  list: () => call<EdgeFleet>('GET', '/api/admin/edges'),
  add: (edge: { name: string; place: string; address: string }) => call<EdgeServer>('POST', '/api/admin/edges', edge),
  join: (id: string, code: string) => call<EdgeServer>('POST', at(id) + '/join', { code }),
  update: (id: string, change: Partial<Pick<EdgeServer, 'name' | 'place' | 'paused' | 'draining' | 'sub_in' | 'requests_out' | 'egress_ip'>>) => call<EdgeServer>('POST', at(id), change),
  remove: (id: string, confirm: boolean) => call<EdgeServer>('POST', at(id) + '/remove', { confirm }),
  settings: (change: Partial<Omit<EdgeSettings, 'main_key' | 'requests_out_ready'>> & { confirm?: boolean }) => call<EdgeSettings>('POST', '/api/admin/edges/settings', change),
}
