import { Clock, TriangleAlert } from 'lucide-react'
import type { CoverageGap, LinkState } from '../api'
import { useT } from '../i18n'
import { n, when } from '../lib'
import { Notice, StatusChip } from '../ui'
import '../styles/pages/advertise.css'

export function LinkStateChip({ state }: { state?: LinkState }) {
  const { t } = useT()
  if (!state) return null
  return state === 'failed' ? (
    <StatusChip tone="danger" icon={TriangleAlert}>{t('The link could not be made')}</StatusChip>
  ) : (
    <StatusChip tone="warn" icon={Clock}>{t('Waiting for the join link')}</StatusChip>
  )
}

/** The full reason a bot-link campaign is not running yet. */
export function LinkStateNotice({ state }: { state?: LinkState }) {
  const { t } = useT()
  if (!state) return null
  return (
    <Notice tone={state === 'failed' ? 'error' : 'warn'}>
      {state === 'failed'
        ? t('The member bot could not make the link. Check its “invite users” right in the channel; it is tried again automatically.')
        : t('The campaign is not shown until the member bot has made its link.')}
    </Notice>
  )
}

/** The member bot is out of the channel, or back and checking again: the numbers stop at valid_until. */
export function GapNotice({ gap }: { gap?: CoverageGap }) {
  const { t } = useT()
  if (!gap) return null
  return (
    <Notice tone={gap.returned_at ? 'warn' : 'error'}>
      {gap.returned_at
        ? t('The member bot is back. Members are being checked again: {done} of {all}.', { done: n(gap.checked ?? 0), all: n(gap.to_check ?? 0) })
        : t('The member bot left this channel. The numbers are valid up to {time}: {members} members. Nothing after that time is counted or paid until a member bot is admin again.', { time: when(gap.valid_until), members: n(gap.members) })}
    </Notice>
  )
}
