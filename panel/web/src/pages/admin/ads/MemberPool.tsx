import { Bot } from 'lucide-react'
import { api } from '../../../api'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { useMe } from '../../../App'
import { canOpen } from '../../../access'
import { Card, CardHeader, EmptyState, ErrorState, LinkButton, Skeleton, StatusChip } from '../../../ui'
import { adsCall, useLive } from '../shared'
import '../../../styles/pages/member-bots.css'

// The member bots the platform counts joins with: how many channels each is
// admin in, how many checks it did in the last hour, and whether it is up.
// Tokens never reach the panel; this is only names and load.

export function MemberPoolCard() {
  const { t } = useT()
  const manages = canOpen(useMe(), '/admin/member-bots')
  const pool = useLive(() => adsCall(api.adminAds.memberPool()), [], 60000)
  const body = () => {
    if (pool.loading) return <Skeleton.List rows={2} />
    if (pool.error || !pool.data) return <ErrorState title={t('The member bot list is not available')} error={pool.error ?? ''} onRetry={pool.reload} />
    if (pool.data.unavailable) return <ErrorState title={t('The member service did not answer')} error={t('The pool is not shown until it does.')} onRetry={pool.reload} />
    if (pool.data.bots.length === 0) return <EmptyState icon={Bot} title={t('No member bots yet')}>{t('Add bot tokens to the member service and they appear here.')}</EmptyState>
    return (
      <ul className="mb-list mb-pool">
        {pool.data.bots.map((b) => (
          <li key={b.username} className="mb-row">
            <span className="mb-who">
              <Bot aria-hidden size={16} />
              <bdi dir="ltr">@{b.username}</bdi>
            </span>
            <span className="mb-load">
              <span>{t('{n} channels', { n: n(b.chats) })}</span>
              <span>{t('{n} checks per hour', { n: n(b.checks_per_hour) })}</span>
            </span>
            <StatusChip tone={b.healthy ? 'ok' : 'danger'}>{b.healthy ? t('Healthy') : t('Not responding')}</StatusChip>
          </li>
        ))}
      </ul>
    )
  }
  return (
    <Card>
      <CardHeader title={t('Member bots')} lead={t('The bots that count joins. A campaign runs only in channels where one of them is an admin.')} />
      {body()}
      {manages && <div className="mb-manage"><LinkButton to="/admin/member-bots" variant="secondary" size="sm" icon={Bot}>{t('Manage member bots')}</LinkButton></div>}
    </Card>
  )
}
