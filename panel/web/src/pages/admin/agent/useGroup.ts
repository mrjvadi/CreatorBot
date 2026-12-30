import { useCallback, useEffect, useState } from 'react'
import { agentGroups, type GroupChange, type GroupDetail, type GroupSettings } from '../../../agentGroupsApi'
import { ApiError } from '../../../api'
import { describe } from '../../../lib'
import { groupProblems } from './groupRules'
import type { SaveState } from './SaveBar'
import { useAttempt } from './useAttempt'

export type GroupState = SaveState & {
  group: GroupDetail | null
  draft: GroupSettings | null
  error: string | null
  missing: boolean
  edit: (change: Partial<GroupSettings>) => void
  /** a change that is not part of the form: state or what was learned */
  act: (change: GroupChange) => Promise<boolean>
}

// useGroup holds one group and the draft of its settings.
export function useGroup(id: string): GroupState {
  const [group, setGroup] = useState<GroupDetail | null>(null)
  const [draft, setDraft] = useState<GroupSettings | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [missing, setMissing] = useState(false)
  const { busy, conflict, fields, failure, attempt, clear } = useAttempt()
  const adopt = useCallback((g: GroupDetail) => {
    setGroup(g)
    setDraft(g.settings)
    clear()
  }, [clear])
  const reload = useCallback(() => {
    setError(null)
    agentGroups.get(id).then(adopt, (e: unknown) => {
      setMissing(e instanceof ApiError && e.status === 404)
      setError(describe(e))
    })
  }, [id, adopt])
  useEffect(reload, [reload])
  const dirty = !!group && !!draft && JSON.stringify(group.settings) !== JSON.stringify(draft)
  const edit = (change: Partial<GroupSettings>) => {
    clear()
    setDraft((d) => d && { ...d, ...change })
  }
  const save = () => (group && draft ? attempt(() => agentGroups.change(group.id, { settings: draft }), adopt, groupProblems(draft)) : null)
  // the form keeps what was typed while the state changes under it
  const act = (change: GroupChange) => (group ? attempt(() => agentGroups.change(group.id, change), setGroup) : Promise.resolve(false))
  const discard = () => group && adopt(group)
  return { group, draft, error, missing, dirty, busy, conflict, fields, failure, edit, act, save, discard, reload }
}
