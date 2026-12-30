import { call } from './api'

export type PanelAdmin = { user: string; permissions: string[]; added_by: string; added_at: string; updated_at: string }
export type AccessList = { owners: string[]; admins: PanelAdmin[]; grantable: string[]; all: string[] }
export type AuditEntry = { id: number; at: string; actor: string; action: string; target?: string; before?: Record<string, unknown>; after?: Record<string, unknown> }
export type AuditPage = { items: AuditEntry[]; next_before?: number; actions: string[] }
export type UserNote = { id: number; user: string; author: string; note: string; at: string }

export const accessApi = {
  list: () => call<AccessList>('GET', '/api/admin/access/admins'),
  save: (telegram_id: string, permissions: string[]) => call('POST', '/api/admin/access/admins', { telegram_id, permissions }),
  remove: (telegram_id: string) => call('POST', '/api/admin/access/admins', { telegram_id, remove: true }),
  audit: (q: Record<string, string | number>) => {
    const p = new URLSearchParams()
    for (const [k, v] of Object.entries(q)) if (v !== '' && v !== 0) p.set(k, String(v))
    return call<AuditPage>('GET', `/api/admin/access/audit?${p}`)
  },
  notes: (id: string) => call<{ items: UserNote[] }>('GET', `/api/admin/users/${encodeURIComponent(id)}/notes`),
  addNote: (id: string, note: string) => call<{ items: UserNote[] }>('POST', `/api/admin/users/${encodeURIComponent(id)}/notes`, { note }),
}
