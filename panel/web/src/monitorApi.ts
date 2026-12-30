import { call } from './api'

// Who the bots in an answer are: instance id → @username and owner.
export type Names = Record<string, { username?: string; owner?: string }>
export type Named = { names?: Names }
export type Component = { id: string; kind: 'bot' | 'service' | 'probe'; name: string; server?: string; product?: string; version?: string; state: string; reason?: string; since: string; seen_at: string }
export type Server = { server: string; last_heartbeat: string; silent: boolean; mem_total_mb?: number; mem_available_mb?: number; disk: { total_mb: number; free_mb: number } }
export type Overview = { at: string; servers: Server[] | null; components: Component[] | null; open_alerts: number; open_errors: number } & Named
export type ErrorGroup = { id: number; source: string; kind: string; message: string; error?: string; count: number; first_at: string; last_at: string; resolved_at?: string; reopened?: number; versions: string[] | null; bots: number }
export type ErrorDetail = ErrorGroup & { samples: { at: string; component: string; version?: string; error?: string; stack?: string }[] | null; sources: { component: string; count: number }[] | null } & Named
export type MonitorBot = { component: Component; errors: ErrorGroup[] | null; users?: number } & Named
export type Alert = { id: number; kind: string; severity: 'urgent' | 'important'; args: Record<string, string>; opened_at: string; updated_at: string; resolved_at?: string; acked_by?: string; muted_until?: string }
export type Action = { at: string; user_id: number; user?: string; action: string; target?: string; result: string }
export type Switches = { switches: { key: string; on: boolean }[] }
export type Recipients = { chats: number[] | null; allowed: number[] | null }
export type CheckReply = { instance: string; at: string; steps: { step: string; result: string; code?: string }[] | null; last_activity?: string }

const base = '/api/admin/monitor'
const bot = (id: string) => `${base}/bots/${encodeURIComponent(id)}`
const query = (q: Record<string, string | number>) => new URLSearchParams(Object.entries(q).filter(([, v]) => v !== '' && v !== 0).map(([k, v]) => [k, String(v)])).toString()

export const monitorApi = {
  overview: () => call<Overview>('GET', `${base}/overview`),
  errors: (q: { status: string; limit: number; offset: number }) => call<{ items: ErrorGroup[] | null; total: number }>('GET', `${base}/errors?${query(q)}`),
  error: (id: number) => call<ErrorDetail>('GET', `${base}/errors/${id}`),
  resolve: (id: number) => call('POST', `${base}/errors/${id}/resolve`),
  alerts: (q: { open: string; limit: number; offset: number }) => call<{ items: Alert[] | null; total: number } & Named>('GET', `${base}/alerts?${query(q)}`),
  ack: (id: number) => call('POST', `${base}/alerts/${id}/ack`),
  mute: (id: number, hours: number) => call('POST', `${base}/alerts/${id}/mute`, { hours }),
  actions: (q: { limit: number; offset: number }) => call<{ items: Action[] | null; more: boolean } & Named>('GET', `${base}/actions?${query(q)}`),
  forget: (name: string) => call('POST', `${base}/services/${encodeURIComponent(name)}/forget`),
  bot: (id: string) => call<MonitorBot>('GET', bot(id)),
  check: (id: string) => call<CheckReply>('POST', `${bot(id)}/check`),
  restart: (id: string) => call('POST', `${bot(id)}/restart`),
  settings: () => call<Switches>('GET', `${base}/settings`),
  setSwitch: (key: string, enabled: boolean) => call<Switches>('POST', `${base}/switches/${encodeURIComponent(key)}`, { enabled }),
  recipients: () => call<Recipients>('GET', `${base}/recipients`),
  setRecipients: (r: { chats: number[]; allowed: number[] }) => call<Recipients>('POST', `${base}/recipients`, r),
}
