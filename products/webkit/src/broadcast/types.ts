// What the broadcast page needs of a product. The post's field names are the
// ones kit/broadcast serves; a product with another API adapts to them.

export type Kind = 'text' | 'copy' | 'forward' | 'code'
export type Status = 'awaiting' | 'ready' | 'queued' | 'running' | 'paused' | 'done' | 'cancelled' | 'failed'

export type Post = {
  id: number
  status: Status
  text: string
  parse_html?: boolean
  button_title: string
  created_at: string
  total: number
  sent: number
  failed: number
  blocked: number
  kind?: Kind
  /** Sends whose outcome is not known; they are never repeated. */
  unknown?: number
  /** How far the run is, when it is not sent + failed + blocked. */
  done?: number
  audience?: string
  code_slug?: string
  pin?: boolean
  auto_delete_minutes?: number
  limited_until?: string | null
  last_error?: string
  messages?: number
  deleted?: number
  delete_requested_at?: string | null
}

export type Draft = {
  kind: Kind
  text: string
  parseHTML: boolean
  code: string
  audience: string
  buttonTitle: string
  buttonURL: string
  pin: boolean
  autoDelete: number
  /** New after each accepted send, so a retried request starts one broadcast. */
  key: string
}

/** A hidden one only names its posts in the history. */
export type Audience = { key: string; label: string; count: number; hidden?: boolean }

export type Listing = { posts: Post[]; audiences?: Audience[] }

/** The product's calls. A missing one means the bot cannot do it. */
export type Source = {
  list: () => Promise<Listing>
  send: (d: Draft) => Promise<unknown>
  cancel: (id: number) => Promise<unknown>
  pause?: (id: number) => Promise<unknown>
  resume?: (id: number) => Promise<unknown>
  deleteMessages?: (id: number) => Promise<unknown>
  /** Sends a ready copy or forward draft. */
  confirm?: (id: number) => Promise<unknown>
  /** Sends the message to the asking admin only. */
  preview?: (d: Draft) => Promise<unknown>
  /** What to say after a preview, for a bot that only queues it. */
  previewDone?: string
}

export const MAX_TEXT = 4000
export const DRAFT_TTL_MS = 10 * 60 * 1000

/** A draft the bot stopped listening for is no longer presented as live. */
export const draftExpired = (p: Post, now = Date.now()) =>
  p.status === 'awaiting' && now - new Date(p.created_at).getTime() > DRAFT_TTL_MS

export const doneOf = (p: Post) => p.done ?? p.sent + p.failed + p.blocked
