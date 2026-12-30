// What the archive page decides on its own, without React: how a state or a
// reason reads, which folder the uploaders will make, how a source's last
// error reads, and which error a write shows next to its button.
import { ApiError } from '../../../api'
import { n } from '../../../lib'
import type { ItemState, Meta, Source } from '../../../archiveApi'

type T = (key: string, params?: Record<string, string | number>) => string
export type Tone = 'neutral' | 'info' | 'ok' | 'warn' | 'orange' | 'danger'

// Pipeline states in the order the operator reads them: work still to do,
// then what was set aside, then done.
export const STATE_ORDER: ItemState[] = ['review', 'failed', 'uncertain', 'protected', 'queued', 'fetching', 'ready', 'published', 'skipped', 'duplicate', 'rejected']

export const STATE_TONE: Record<ItemState, Tone> = {
  queued: 'neutral', fetching: 'info', review: 'warn', ready: 'info', published: 'ok', skipped: 'neutral',
  protected: 'orange', duplicate: 'neutral', failed: 'danger', uncertain: 'danger', rejected: 'neutral',
}

export function stateLabel(s: ItemState, t: T): string {
  const k: Record<ItemState, string> = {
    queued: 'Waiting', fetching: 'Fetching the file', review: 'Needs review', ready: 'Ready to publish', published: 'Published',
    skipped: 'Skipped', protected: 'Protected', duplicate: 'Duplicate', failed: 'Failed', uncertain: 'Uncertain', rejected: 'Rejected',
  }
  return t(k[s])
}

const REASONS: Record<string, string> = {
  service_message: 'The post is only a service message',
  no_file_or_bot_link: 'The post has no file and no bot link',
  low_confidence: 'The title could not be read with confidence',
  protected_content: 'The channel forbids forwarding this file',
  flow_timeout: 'The bot did not answer in time',
  too_many_gates: 'The bot asked to join too many channels',
  no_file_from_bot: 'The bot sent no file',
  join_refused_by_policy: 'The account policy does not allow joining what the bot asked for',
  same_file: 'The same file is already in the archive',
  same_episode: 'This episode in this quality is already archived',
}

/** A reason code in plain words; an unknown code is still honest. */
export function reasonText(reason: string | undefined, t: T): string {
  if (!reason) return ''
  if (reason.startsWith('write_uncertain')) return t('A send to Telegram may or may not have happened; check before retrying')
  const k = REASONS[reason.split(':')[0] ?? reason]
  return k ? t(k) : t('Stopped for a reason this page does not know ({code})', { code: reason })
}

/** The reasons an operator can filter by. */
export const REASON_CODES = Object.keys(REASONS)

/** The folder the uploaders will create for a file: films and series differ. */
export function folderPath(m: Pick<Meta, 'kind' | 'title' | 'season'>, t: T): string {
  const title = m.title.trim() || t('Title')
  if (m.kind === 'film') return `${t('Films folder')}/${title}`
  const base = `${t('Series folder')}/${title}`
  return m.season && m.season > 0 ? `${base}/${t('Season {n}', { n: n(m.season) })}` : base
}

/** «S02E04» like the sources write it, empty for a film. */
export function episodeCode(m: Pick<Meta, 'kind' | 'season' | 'episode'>): string {
  if (m.kind !== 'series' || !m.season || !m.episode) return ''
  return `S${String(m.season).padStart(2, '0')}E${String(m.episode).padStart(2, '0')}`
}

/** What a source's last error means, in words; the raw text is a detail. */
export function sourceErrorText(src: Source, t: T): string {
  const e = (src.last_error ?? '').toLowerCase()
  if (!e) return ''
  if (e.includes('flood')) return t('Telegram asked the account to wait; the source resumes by itself')
  if (e.includes('uncertain')) return t('A send may or may not have happened; an operator must check the item')
  if (e.includes('timeout') || e.includes('deadline')) return t('Telegram did not answer in time')
  if (e.includes('auth') || e.includes('logged') || e.includes('session')) return t('The account is not logged in to Telegram')
  if (e.includes('denied') || e.includes('policy') || e.includes('permission')) return t('The account policy refused the call')
  return t('The last attempt failed')
}

const WRITE_ERRORS: Record<string, string> = {
  bad_source: 'The channel must look like @name and the rate must be 1 to 60 posts a minute',
  bad_account: 'The account name is not valid',
  bad_state: 'That state is not valid',
  bad_backfill: 'The post number is not valid',
  bad_meta: 'The title and the kind are required',
  bad_selection: 'Pick at least one file',
  no_title: 'The title says nothing once tags and numbers are taken out',
  reason_required: 'Write the reason',
  bad_note: 'The reason is too long (200 characters at most)',
  handle_exists: 'This channel is already a source',
  bad_id: 'That item no longer exists',
}

/** The sentence shown next to a control whose write failed. */
export function writeError(e: unknown, t: T, fallback: (raw: string) => string): string {
  if (e instanceof ApiError) {
    const k = WRITE_ERRORS[e.reason]
    if (k) return t(k)
    if (e.status === 404) return t('That item no longer exists')
    if (e.status === 409) return t('The state changed meanwhile; reload and try again')
  }
  return fallback(e instanceof Error ? e.message : '')
}
