// The one fetch wrapper a product panel needs: JSON in, JSON out, same-origin
// cookies, and every failure turned into an English dictionary key that the UI
// passes through t(). Every URL the apps pass is relative ("api/…"), so the
// panel works under whatever prefix the hub mounts it at.

import { currentLang } from './i18n'

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
    /** The server's machine code ("not_admin"), when it sent one. */
    public code = '',
    /** The field or key the server named in a refusal ("title"), or ''. */
    public field = '',
    /** The parsed answer, for what a product puts beside the code. */
    public body: unknown = null,
  ) {
    super(message)
  }
}

export type ApiOptions = {
  /** Server error code → English sentence (a dictionary key). */
  codes?: Record<string, string>
  /** Show a server error text that is not in `codes` as it is (default: hide it behind a generic sentence). */
  showServerText?: boolean
  /** The sentence for a status the kit has no sentence for (default: "Not found" for 404, else "Something went wrong"). */
  fallback?: (status: number) => string
}

export type Call = <T>(method: string, path: string, body?: unknown) => Promise<T>

function statusMessage(status: number, fallback: ApiOptions['fallback']): string {
  if (status === 401) return 'Your login has expired; reload the page to sign in again.'
  if (status === 403) return 'You do not have permission for this'
  if (status === 502) return 'The bot is not reachable'
  if (fallback) return fallback(status)
  return status === 404 ? 'Not found' : 'Something went wrong'
}

function errorField(data: unknown): string {
  if (!data || typeof data !== 'object') return ''
  const v = 'field' in data ? data.field : 'key' in data ? data.key : ''
  return typeof v === 'string' ? v : ''
}

function errorCode(data: unknown): string {
  return data && typeof data === 'object' && 'error' in data && typeof data.error === 'string' ? data.error : ''
}

// What the server says to a person is written in the panel's language.
function headers(body: unknown): Record<string, string> {
  // A form sets its own type, with the boundary.
  const json = body !== undefined && !(body instanceof FormData)
  return { 'Accept-Language': currentLang, ...(json ? { 'Content-Type': 'application/json' } : {}) }
}

/** Builds the `call` function a product's API modules share. */
export function createApi(options: ApiOptions = {}): { call: Call } {
  const call: Call = async <T,>(method: string, path: string, body?: unknown) => {
    const res = await fetch(path, {
      method,
      headers: headers(body),
      body: body === undefined ? undefined : body instanceof FormData ? body : JSON.stringify(body),
      credentials: 'same-origin',
    })
    if (res.status === 204) return undefined as T
    const text = await res.text()
    let data: unknown = null
    try {
      data = text ? JSON.parse(text) : null
    } catch {
      /* a non-JSON body is the hub or a proxy speaking, not the API */
    }
    if (!res.ok) {
      const raw = errorCode(data)
      const known = options.codes?.[raw]
      const msg = known ?? (options.showServerText && raw ? raw : statusMessage(res.status, options.fallback))
      throw new ApiError(res.status, msg, raw, errorField(data), data)
    }
    return data as T
  }
  return { call }
}
