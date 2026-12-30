import { useState } from 'react'
import { MessagesSquare } from 'lucide-react'
import type { Features } from '../../../agentApi'
import { agentGroups, type GroupDetail } from '../../../agentGroupsApi'
import { useT } from '../../../i18n'
import { Link, n, when } from '../../../lib'
import { Button, Card, CardHeader, Confirm, EmptyState, ErrorState, Skeleton, useErrorText } from '../../../ui'
import { useFail } from '../shared'
import { GroupChips } from './GroupChips'
import { GroupForm } from './GroupForm'
import { GroupLearned } from './GroupLearned'
import { GROUPS } from './groupPath'
import { RequestsCard } from './RequestsCard'
import { SaveBar } from './SaveBar'
import { useGroup, type GroupState } from './useGroup'
import { useLeaveGuard } from './useLeaveGuard'

export function GroupPage({ id, global }: { id: string; global: Features }) {
  const { t } = useT()
  const state = useGroup(id)
  const guard = useLeaveGuard(state.dirty, `${GROUPS}/${id}`)
  const { group, draft, error, missing, reload } = state
  return (
    <div className="agn-stack">
      <Link to={GROUPS} className="agn-back">{t('Back to {page}', { page: t('Groups') })}</Link>
      {missing && <Card><EmptyState icon={MessagesSquare} title={t('This group is not known to the agent')} /></Card>}
      {!missing && !group && (error ? <ErrorState error={error} onRetry={reload} /> : <Skeleton.Page />)}
      {group && draft && (
        <>
          <Head state={state} group={group} />
          <GroupForm state={state} draft={draft} global={global} />
          <GroupLearned state={state} adapted={group.adapted} />
          <RequestsCard scope="groups" id={group.id} />
          <SaveBar state={state} />
        </>
      )}
      <Confirm
        open={guard.leavingTo !== null}
        title={t('Leave without saving?')}
        consequence={t('Your changes to this group have not been saved.')}
        confirmLabel={t('Leave')}
        onConfirm={guard.leave}
        onClose={guard.stay}
      />
    </div>
  )
}

function Head({ state, group }: { state: GroupState; group: GroupDetail }) {
  const { t } = useT()
  const words = useErrorText()
  const fail = useFail()
  const [asking, setAsking] = useState(false)
  const [removing, setRemoving] = useState(false)
  const remove = async () => {
    setRemoving(true)
    try {
      await agentGroups.forget(group.id)
      window.location.hash = GROUPS
    } catch (e) {
      fail(e)
      setRemoving(false)
      setAsking(false)
    }
  }
  return (
    <Card as="section">
      <CardHeader title={<bdi dir="auto">{group.title || group.id}</bdi>} action={<GroupChips group={group} />} />
      <p className="agn-sub"><bdi dir="ltr">{group.username ? `@${group.username} · ` : ''}{group.id}</bdi></p>
      <p className="agn-sub">
        {t('{today} answers today, {all} in all', { today: n(group.answers_today), all: n(group.answers) })} · {t('Added on')} {when(group.joined_at, 'date')}
      </p>
      <div className="agn-buttons">
        {group.state !== 'approved' && <Button size="sm" disabled={state.busy} onClick={() => void state.act({ state: 'approved' })}>{t('Approve')}</Button>}
        {group.state !== 'blocked' && <Button size="sm" variant="danger" disabled={state.busy} onClick={() => void state.act({ state: 'blocked' })}>{t('Block')}</Button>}
        <Button size="sm" variant="ghost" onClick={() => setAsking(true)}>{t('Remove from the list')}</Button>
      </div>
      {state.failure && !state.dirty && <p className="agn-error" role="alert">{words(state.failure)}</p>}
      <Confirm
        open={asking}
        title={t('Remove this group?')}
        consequence={t('Its settings and talk are forgotten. The bot does not leave the group; to silence it, block it instead.')}
        confirmLabel={t('Remove from the list')}
        busy={removing}
        onConfirm={() => void remove()}
        onClose={() => setAsking(false)}
      />
    </Card>
  )
}
