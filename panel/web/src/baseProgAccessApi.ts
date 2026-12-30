import { call } from './api'

// Who may use each baseProg service, and the check an admin asks for.
export type ServiceCheck = { at: string; ok: boolean; reason: string }

export type ServiceAccess = {
  name: string
  title: string
  description: string
  documented: boolean
  instances: number
  versions: string[]
  endpoints: string[]
  private: boolean
  public: boolean
  unread: boolean // the server could not read the switches
  blocked: string // why nothing can be switched on, '' when it can
  public_blocked: string
  checkable: boolean
  check: ServiceCheck | null
}

const path = (name: string, what: string) => '/api/admin/baseprog/services/' + encodeURIComponent(name) + '/' + what

export const baseProgAccess = {
  set: (name: string, access: { private: boolean; public: boolean }) => call<ServiceAccess>('PUT', path(name, 'access'), access),
  check: (name: string) => call<ServiceAccess>('POST', path(name, 'check')),
}
