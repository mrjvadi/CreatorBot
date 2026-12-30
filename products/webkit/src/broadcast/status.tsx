import { AlertTriangle, Ban, CheckCircle2, Clock, Hourglass, Pause, Send, type LucideIcon } from 'lucide-react'
import { useT } from '@kit/i18n'
import { draftExpired, type Post, type Status } from './types'

const STATUS: Record<Status, { label: string; tone: string; icon: LucideIcon }> = {
  awaiting: { label: 'Awaiting', tone: 'warn', icon: Hourglass },
  ready: { label: 'Needs confirmation', tone: 'warn', icon: Clock },
  queued: { label: 'Queued', tone: 'warn', icon: Clock },
  running: { label: 'Sending', tone: 'info', icon: Send },
  paused: { label: 'Sending paused', tone: 'warn', icon: Pause },
  done: { label: 'Done', tone: 'ok', icon: CheckCircle2 },
  failed: { label: 'Failed', tone: 'off', icon: AlertTriangle },
  cancelled: { label: 'Stopped', tone: 'off', icon: Ban },
}

export function StatusPill({ post }: { post: Post }) {
  const { t } = useT()
  const s = STATUS[draftExpired(post) ? 'cancelled' : post.status] ?? STATUS.cancelled
  return (
    <span className={'pill ' + s.tone}>
      <s.icon aria-hidden /> {t(s.label)}
    </span>
  )
}
