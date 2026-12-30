import type { Group, GroupState } from '../../../agentGroupsApi'
import { useT } from '../../../i18n'
import { StatusChip, type Tone } from '../../../ui'

export const STATES: Record<GroupState, { label: string; tone: Tone }> = {
  new: { label: 'Newly added', tone: 'info' },
  approved: { label: 'Approved group', tone: 'ok' },
  blocked: { label: 'Blocked', tone: 'danger' },
}

// The operator's decision, and whether the agent speaks there now.
export function GroupChips({ group }: { group: Group }) {
  const { t } = useT()
  const state = STATES[group.state] ?? { label: group.state, tone: 'neutral' as const }
  return (
    <span className="chips">
      <StatusChip tone={state.tone}>{t(state.label)}</StatusChip>
      {!group.present
        ? <StatusChip tone="warn">{t('Bot removed')}</StatusChip>
        : group.state !== 'blocked' && !group.answering && <StatusChip>{t('Not answering')}</StatusChip>}
    </span>
  )
}
