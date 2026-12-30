import { AlertTriangle, Hourglass } from 'lucide-react'
import { Progress } from '@kit/chart'
import { useT } from '@kit/i18n'
import { n, when } from '@kit/lib'
import { doneOf, type Post } from './types'

// Why a run stopped by itself, where the server sends a code.
const REASON: Record<string, string> = {
  unreachable: 'Paused: Telegram could not be reached. Resume when the connection is back.',
  unauthorized: 'Paused: Telegram refused the bot. Check the bot token.',
}

/** How far a post got, what became of each send, and why it waits or stopped. */
export function Delivery({ post: p }: { post: Post }) {
  const { t } = useT()
  if (p.status === 'queued' || p.status === 'awaiting' || p.status === 'ready') return null
  const done = doneOf(p)
  const pct = p.total ? Math.min(100, Math.round((100 * done) / p.total)) : 0
  const tone = p.status === 'failed' ? 'danger' : p.status === 'done' ? 'ok' : 'accent'
  const nums = [
    { label: 'Delivered', value: p.sent, tone: 'ok' },
    { label: 'Blocked the bot', value: p.blocked, tone: p.blocked ? 'warn' : '' },
    { label: 'Failed', value: p.failed, tone: p.failed ? 'danger' : '' },
    ...(p.unknown ? [{ label: 'Unclear, not sent again', value: p.unknown, tone: 'warn' }] : []),
  ]
  return (
    <div className="bc-prog">
      <Progress value={done} max={p.total} tone={tone} ariaLabel={t('Progress')} label={t('{a} of {b}', { a: n(done), b: n(p.total) })} valueText={n(pct) + '%'} />
      <dl className="bc-nums">
        {nums.map((x) => (
          <div key={x.label} className={x.tone}><dd>{n(x.value)}</dd><dt>{t(x.label)}</dt></div>
        ))}
      </dl>
      <Notes post={p} />
    </div>
  )
}

function Notes({ post: p }: { post: Post }) {
  const { t } = useT()
  const waiting = p.status === 'running' && p.limited_until && new Date(p.limited_until).getTime() > Date.now()
  const why = p.last_error ? t(REASON[p.last_error] ?? p.last_error) : ''
  return (
    <>
      {waiting && (
        <div className="notice notice-warn bc-warn">
          <Hourglass aria-hidden />
          <div>{t('Telegram is limiting the speed. Waiting until {when}, then sending continues.', { when: when(p.limited_until!) })}</div>
        </div>
      )}
      {why && (p.status === 'failed' || p.status === 'paused') && (
        <div className={'notice bc-warn ' + (p.status === 'failed' ? 'notice-error' : 'notice-warn')} role="alert">
          <AlertTriangle aria-hidden />
          <div>{p.status === 'failed' ? t('It stopped: {why}', { why }) : why}</div>
        </div>
      )}
      {p.delete_requested_at != null && (p.messages ?? 0) > 0 && <Deleting post={p} />}
    </>
  )
}

function Deleting({ post: p }: { post: Post }) {
  const { t } = useT()
  const deleted = p.deleted ?? 0
  const messages = p.messages ?? 0
  return (
    <div className="bc-del">
      <Progress value={deleted} max={messages} ariaLabel={t('Deleted from chats')} tone="warn" size="sm"
        label={(deleted < messages ? t('Deleting…') + ' ' : '') + t('{a} of {b} messages processed', { a: n(deleted), b: n(messages) })} />
    </div>
  )
}
