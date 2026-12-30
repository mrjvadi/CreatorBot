import { useCallback, useEffect, useRef, useState } from 'react'
import { ExternalLink } from 'lucide-react'
import type { ChatKind, ChatState, JoinSample, Label, PubChat, Reason } from '../../../publishersApi'
import { useT } from '../../../i18n'
import { Link, amount, describe, n, toMinor } from '../../../lib'
import { StatusChip, type Tone } from '../../../ui'

// Pieces the publisher, verification and audit pages share.

/** The label a score has (same bands as the ads service: 70 / 40 / 20). */
export const labelOf = (score: number): Label => (score >= 70 ? 'trusted' : score >= 40 ? 'normal' : score >= 20 ? 'suspicious' : 'high_risk')

/** The source key a chat is scored under. */
export const sourceOf = (c: Pick<PubChat, 'id' | 'kind'>): string => (c.kind === 'channel' ? 'chan:' : 'grp:') + c.id

const LABEL: Record<Label, { tone: Tone; text: string }> = {
  trusted: { tone: 'ok', text: 'Trusted' },
  normal: { tone: 'info', text: 'Normal' },
  suspicious: { tone: 'warn', text: 'Suspicious' },
  high_risk: { tone: 'danger', text: 'High risk' },
}
export function LabelChip({ label }: { label: Label }) {
  const { t } = useT()
  const x = LABEL[label] ?? { tone: 'neutral' as Tone, text: label }
  return <StatusChip tone={x.tone}>{t(x.text)}</StatusChip>
}

const STATE: Record<ChatState, { tone: Tone; text: string }> = {
  measuring: { tone: 'info', text: 'Measuring' },
  review: { tone: 'warn', text: 'Awaiting review' },
  active: { tone: 'ok', text: 'Active' },
  disabled: { tone: 'neutral', text: 'Disabled' },
  banned: { tone: 'danger', text: 'Banned' },
  suspicious: { tone: 'orange', text: 'Suspicious' },
}
export function ChatStateChip({ state }: { state: ChatState }) {
  const { t } = useT()
  const x = STATE[state] ?? { tone: 'neutral' as Tone, text: state }
  return <StatusChip tone={x.tone}>{t(x.text)}</StatusChip>
}
export const CHAT_STATES = Object.keys(STATE) as ChatState[]
export const stateText = (s: ChatState) => STATE[s].text

export function KindText({ kind }: { kind: ChatKind }) {
  const { t } = useT()
  return <>{kind === 'channel' ? t('Channel') : t('Group')}</>
}

/** A chat's title, linked to Telegram when it has a public username. */
export function ChatName({ chat }: { chat: Pick<PubChat, 'title' | 'username'> }) {
  return (
    <span className="pub-name">
      <strong>{chat.title}</strong>
      {chat.username && (
        <a className="muted small ltr" dir="ltr" href={`https://t.me/${chat.username}`} target="_blank" rel="noreferrer noopener">
          @{chat.username} <ExternalLink size={12} aria-hidden />
        </a>
      )}
    </span>
  )
}

/** TON per 1000 joins, as typed (null: not a positive amount). */
export const rateMinor = (s: string): number | null => toMinor(s)
export const rateText = (minor: number): string => (minor > 0 ? String(minor / 1e9) : '')

// ── reasons ────────────────────────────────────────────────────────────────

const SHARE = new Set(['instant_clicks', 'fixed_delay', 'same_hour', 'short_stays', 'low_retention', 'farm_users', 'thin_accounts', 'low_reach'])
const REASON: Record<string, string> = {
  instant_clicks: 'Joined within seconds of the post: {v}',
  fixed_delay: 'Same reaction delay every time: {v}',
  same_hour: 'Always joins in the same hour of the day: {v}',
  short_stays: 'Left soon after joining: {v}',
  low_retention: 'Few members stay to the end of the term: {v}',
  mass_join: 'Joins in sudden bursts: {v} bursts',
  farm_users: 'Users who join many channels and leave: {v}',
  thin_accounts: 'Accounts with no photo, name or history: {v}',
  count_spikes: 'Member count jumps then drops: {v} times',
  low_reach: 'Few people see the posts: {v}',
}

export function reasonText(t: (k: string, p?: Record<string, string | number>) => string, r: Reason): string {
  const key = REASON[r.key]
  if (!key) return `${r.key}: ${n(r.value)}`
  return t(key, { v: SHARE.has(r.key) ? n(r.value, { style: 'percent', maximumFractionDigits: 0 }) : n(Math.round(r.value)) })
}

export function Reasons({ items }: { items: Reason[] }) {
  const { t } = useT()
  if (items.length === 0) return <p className="muted small">{t('Nothing lowered this score.')}</p>
  return (
    <ul className="pub-reasons">
      {items.map((r) => (
        <li key={r.key}>
          <span>{reasonText(t, r)}</span>
          <span className="pub-pts" dir="ltr">−{n(r.points)}</span>
        </li>
      ))}
    </ul>
  )
}

// ── joins ──────────────────────────────────────────────────────────────────

/** 4 → «۴ ثانیه», 190 → «۳ دقیقه» … */
export function delayText(t: (k: string, p?: Record<string, string | number>) => string, s: number): string {
  if (s < 60) return t('{n} s', { n: n(s) })
  if (s < 3600) return t('{n} min', { n: n(Math.round(s / 60)) })
  if (s < 86400) return t('{n} h', { n: n(Math.round(s / 3600)) })
  return t('{n} d', { n: n(Math.round(s / 86400)) })
}
/** Reactions faster than this are what the instant_clicks signal counts. */
export const INSTANT_S = 5
export const isInstant = (j: JoinSample) => j.delay_s < INSTANT_S

// ── paging ─────────────────────────────────────────────────────────────────

export type Paged<T> = { items: T[]; loading: boolean; more: boolean; error: string | null; loadMore: () => void; reload: () => void; total?: number }

/** A cursor-paged list that keeps what it has and appends on «more». The first page reloads when deps change. */
export function usePaged<T>(load: (cursor: string) => Promise<{ items: T[]; next?: string; total?: number }>, deps: unknown[]): Paged<T> {
  const [st, setSt] = useState<{ items: T[]; next: string; total?: number; error: string | null; busy: boolean }>({ items: [], next: '', error: null, busy: true })
  const seq = useRef(0)
  const loadRef = useRef(load)
  loadRef.current = load
  const run = useCallback((cursor: string, append: boolean) => {
    const id = ++seq.current
    setSt((s) => ({ ...s, busy: true, error: null }))
    loadRef.current(cursor).then(
      (p) => id === seq.current && setSt((s) => ({ items: append ? [...s.items, ...p.items] : p.items, next: p.next ?? '', total: p.total, error: null, busy: false })),
      (e) => id === seq.current && setSt((s) => ({ ...s, error: describe(e), busy: false })),
    )
  }, [])
  useEffect(() => {
    run('', false)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps)
  return { items: st.items, loading: st.busy, more: !!st.next, error: st.error, total: st.total, loadMore: () => run(st.next, true), reload: () => run('', false) }
}

/** A jump to another publisher page, carrying its query. */
export function Jump({ to, children }: { to: string; children: React.ReactNode }) {
  return <Link to={to} className="pub-jump">{children}</Link>
}

export const rateFmt = (minor: number) => amount(minor)
export const ASSET = 'TON'
