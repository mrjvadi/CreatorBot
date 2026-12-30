// The shared media archive, as the hub serves it (internal/hub/archive.go).
// Shapes mirror platform-contracts/archive/v1.
import { ApiError, call } from './api'

export type SourceState = 'running' | 'paused'
export type Source = {
  id: number
  handle: string
  account: string
  state: SourceState
  rate_per_min: number
  cursor: number
  backfill_cursor: number
  backfill_active: boolean
  backfill_until_id?: number
  last_error?: string
}
export type ItemState = 'queued' | 'fetching' | 'review' | 'ready' | 'published' | 'skipped' | 'protected' | 'duplicate' | 'failed' | 'uncertain' | 'rejected'
export type Kind = 'film' | 'series'
/** sub: Persian subtitles, dub: dubbed; absent when the source says nothing. */
export type Variant = 'sub' | 'dub'
export type Meta = { kind: Kind; title: string; year?: number; season?: number; episode?: number; quality?: string; variant?: Variant }
export type PipelineItem = {
  id: number
  source_id: number
  post_id: number
  state: ItemState
  step: string
  reason?: string
  attempts: number
  confidence: number
  meta: Meta
  transcript?: string
  asset?: string
}
export type CatalogItem = Meta & { asset: string; state: 'published' | 'withdrawn'; group_chat_id: number; message_ids: number[]; caption?: string; cursor: number; group_key?: string }
/** What every file of one title shares. */
export type GroupHead = { group_key: string; title: string; kind: Kind; year?: number }
/** One file of a title waiting for review. */
export type ReviewItem = { id: number; post_id: number; season?: number; episode?: number; quality?: string; variant?: Variant; confidence: number; reason?: string; file_name?: string }
export type ReviewGroup = GroupHead & { items: ReviewItem[] }
export type AssetGroup = GroupHead & { items: CatalogItem[] }
export type GroupFix = { group_key: string; title?: string; kind?: Kind; year?: number; clear_year?: boolean }
export type Stats = { by_state: Partial<Record<ItemState, number>>; published: number; withdrawn: number; latest_cursor: number }
export type ItemFilter = { state?: string; reason?: string; source?: number; limit?: number; offset?: number }

/** The one message the pages recognise for «nobody is serving the archive». */
export const ARCHIVE_DOWN = 'The shared archive is not available'

// The service is optional and not deployed everywhere: 501 (this panel has no
// archive), 502/503 (nobody answers) all mean the same thing to the operator.
function reach<T>(p: Promise<T>): Promise<T> {
  return p.catch((e) => {
    if (e instanceof ApiError && (e.status === 501 || e.status === 502 || e.status === 503 || e.code === 'unavailable')) throw new Error(ARCHIVE_DOWN)
    throw e
  })
}

const A = '/api/admin/archive'
const q = (o: Record<string, string | number | undefined>) => {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(o)) if (v !== undefined && v !== '' && v !== 0) p.set(k, String(v))
  const s = p.toString()
  return s ? '?' + s : ''
}

export const archive = {
  sources: () => reach(call<{ sources: Source[] }>('GET', `${A}/sources`)),
  saveSource: (b: { id: number; handle: string; account: string; rate_per_min: number }) => reach(call<{ source: Source }>('POST', `${A}/sources/save`, b)),
  setState: (id: number, state: SourceState) => reach(call<{ source: Source }>('POST', `${A}/sources/${id}/state`, { state })),
  backfill: (id: number, until_id: number, off = false) => reach(call<{ source: Source }>('POST', `${A}/sources/${id}/backfill`, { until_id, off })),
  stats: () => reach(call<Stats>('GET', `${A}/stats`)),
  items: (f: ItemFilter) => reach(call<{ items: PipelineItem[]; total: number }>('GET', `${A}/items${q({ ...f })}`)),
  /** Reads the posts skipped as having no file or link again; nothing already forwarded is repeated. */
  reprocess: (source_id = 0) => reach(call<{ queued: number }>('POST', `${A}/items/reprocess`, { source_id })),
  retry: (id: number) => reach(call<{ item: PipelineItem }>('POST', `${A}/items/${id}/retry`, {})),
  reviews: (limit = 50, offset = 0) => reach(call<{ items: PipelineItem[]; total: number }>('GET', `${A}/reviews${q({ limit, offset })}`)),
  fix: (id: number, meta: Meta) => reach(call<{ item: PipelineItem }>('POST', `${A}/reviews/${id}/fix`, { meta })),
  approve: (id: number) => reach(call<{ item: PipelineItem }>('POST', `${A}/reviews/${id}/approve`, {})),
  reject: (id: number) => reach(call<{ item: PipelineItem }>('POST', `${A}/reviews/${id}/reject`, {})),
  assets: (query: string, state: string, limit = 50, offset = 0) => reach(call<{ items: CatalogItem[]; total: number }>('GET', `${A}/assets${q({ q: query, state, limit, offset })}`)),
  reviewGroups: (limit = 20, offset = 0) => reach(call<{ groups: ReviewGroup[]; total: number; files: number }>('GET', `${A}/review-groups${q({ limit, offset })}`)),
  fixGroup: (b: GroupFix) => reach(call<{ group: ReviewGroup; merged?: boolean }>('POST', `${A}/review-groups/fix`, b)),
  approveGroup: (group_key: string, item_ids: number[], all = false) => reach(call<{ changed: number }>('POST', `${A}/review-groups/approve`, all ? { group_key, all } : { group_key, item_ids })),
  rejectGroup: (group_key: string, item_ids: number[], all = false) => reach(call<{ changed: number }>('POST', `${A}/review-groups/reject`, all ? { group_key, all } : { group_key, item_ids })),
  assetGroups: (query: string, state: string, limit = 20, offset = 0) => reach(call<{ groups: AssetGroup[]; total: number }>('GET', `${A}/asset-groups${q({ q: query, state, limit, offset })}`)),
  withdraw: (asset: string, reason: string) => reach(call<{ changed: boolean }>('POST', `${A}/assets/withdraw`, { asset, reason })),
}
