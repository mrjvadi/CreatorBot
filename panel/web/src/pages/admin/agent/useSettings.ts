import { useCallback, useEffect, useState } from 'react'
import { agentApi, type AgentSettings } from '../../../agentApi'
import { describe } from '../../../lib'
import { problems, type FieldErrors } from './rules'
import { useAttempt } from './useAttempt'

export type SettingsState = {
  /** what the service holds; null until it was read */
  saved: AgentSettings | null
  /** what the forms show */
  draft: AgentSettings | null
  error: string | null
  dirty: boolean
  busy: boolean
  conflict: boolean
  fields: FieldErrors
  /** why the last save failed, apart from a conflict or a field */
  failure: string | null
  edit: (change: Partial<AgentSettings>) => void
  discard: () => void
  reload: () => void
  save: () => Promise<boolean>
  /** turns the agent on or off without saving anything else */
  setActive: (on: boolean) => Promise<boolean>
}

// put saves and reads back, so the next save carries the service's version.
const put = async (s: AgentSettings) => {
  await agentApi.saveSettings(s)
  return agentApi.settings()
}

// useSettings holds the one draft the tabs share, so moving between them loses
// nothing.
export function useSettings(): SettingsState {
  const [saved, setSaved] = useState<AgentSettings | null>(null)
  const [draft, setDraft] = useState<AgentSettings | null>(null)
  const [error, setError] = useState<string | null>(null)
  const { busy, conflict, fields, failure, attempt, clear } = useAttempt()
  const adopt = useCallback((s: AgentSettings) => {
    setSaved(s)
    setDraft(s)
    clear()
  }, [clear])
  const reload = useCallback(() => {
    setError(null)
    agentApi.settings().then(adopt, (e: unknown) => setError(describe(e)))
  }, [adopt])
  useEffect(reload, [reload])

  const dirty = !!saved && !!draft && JSON.stringify(saved) !== JSON.stringify(draft)
  const edit = (change: Partial<AgentSettings>) => {
    clear()
    setDraft((d) => d && { ...d, ...change })
  }
  const discard = () => saved && adopt(saved)
  const save = () => (draft ? attempt(() => put(draft), adopt, problems(draft)) : Promise.resolve(false))
  const setActive = (active: boolean) =>
    saved
      ? attempt(() => put({ ...saved, active }), (next) => {
          setSaved(next)
          setDraft((d) => (d && dirty ? { ...d, active: next.active, version: next.version } : next))
        })
      : Promise.resolve(false)
  return { saved, draft, error, dirty, busy, conflict, fields, failure, edit, discard, reload, save, setActive }
}
