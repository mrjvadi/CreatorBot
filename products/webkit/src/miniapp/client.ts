// The mini app's session and requests. The launch data is traded once for a
// token that lives only in this module (never in storage or an URL) and is
// sent as a bearer header; when it runs out one more trade is made.

export class ApiError extends Error {
  constructor(
    public status: number,
    /** The server's machine code ("blocked", "join"…), or "network"/"timeout". */
    public code: string,
    /** The server's sentence in the person's language, '' when there is none. */
    public text = '',
    /** The whole error body, for the extras some codes carry. */
    public body: Record<string, unknown> = {},
  ) {
    super(code)
  }
}

/** Whether the server has judged the request, so a next try is a new attempt. */
export function judged(e: unknown): boolean {
  return e instanceof ApiError && e.status >= 400 && e.status < 500 && ![401, 408, 429].includes(e.status)
}

export type Session<M> = M & { token: string }

export type Client<M> = {
  session: () => Promise<Session<M>>
  get: <T>(path: string) => Promise<T>
  post: <T>(path: string, body?: unknown) => Promise<T>
  /** Sends a file as the raw body, typed by the file. */
  upload: <T>(path: string, file: Blob) => Promise<T>
}

type Options = { base: string; initData: string; language: () => string; timeoutMs?: number; uploadTimeoutMs?: number }

async function readBody(res: Response): Promise<Record<string, unknown>> {
  try {
    const v: unknown = JSON.parse(await res.text())
    return v && typeof v === 'object' ? (v as Record<string, unknown>) : {}
  } catch {
    return {}
  }
}

async function send<T>(url: string, init: RequestInit, timeoutMs: number): Promise<T> {
  const abort = new AbortController()
  const timer = window.setTimeout(() => abort.abort(), timeoutMs)
  let res: Response
  try {
    res = await fetch(url, { ...init, signal: abort.signal, credentials: 'omit', cache: 'no-store' })
  } catch {
    throw new ApiError(0, abort.signal.aborted ? 'timeout' : 'network')
  } finally {
    window.clearTimeout(timer)
  }
  const body = await readBody(res)
  if (res.ok) return body as T
  const code = typeof body.error === 'string' ? body.error : `http_${res.status}`
  throw new ApiError(res.status, code, typeof body.message === 'string' ? body.message : '', body)
}

export function createClient<M>(o: Options): Client<M> {
  let pending: Promise<Session<M>> | null = null
  const headers = (extra: Record<string, string> = {}) => ({ 'Accept-Language': o.language(), ...extra })

  const session = () => {
    pending ??= send<Session<M>>(`${o.base}/session`, { method: 'POST', headers: headers({ 'Content-Type': 'application/json' }), body: JSON.stringify({ init_data: o.initData }) }, o.timeoutMs ?? 20000).catch((e: unknown) => {
      pending = null
      throw e
    })
    return pending
  }

  async function call<T>(method: string, path: string, body: BodyInit | undefined, type: string | null, timeoutMs: number): Promise<T> {
    for (let again = false; ; again = true) {
      const { token } = await session()
      try {
        return await send<T>(o.base + path, { method, body, headers: headers({ Authorization: `Bearer ${token}`, ...(type ? { 'Content-Type': type } : {}) }) }, timeoutMs)
      } catch (e) {
        // A 401 was never processed, so trying once with a new token is safe.
        if (!(e instanceof ApiError) || e.status !== 401 || again) throw e
        pending = null
      }
    }
  }

  const quick = o.timeoutMs ?? 20000
  return {
    session,
    get: (path) => call('GET', path, undefined, null, quick),
    post: (path, body) => call('POST', path, body === undefined ? undefined : JSON.stringify(body), body === undefined ? null : 'application/json', quick),
    upload: (path, file) => call('POST', path, file, file.type, o.uploadTimeoutMs ?? 90000),
  }
}
