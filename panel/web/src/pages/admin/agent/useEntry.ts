import { useCallback, useEffect, useState } from 'react'
import { agentKnowledge, type EntryChange, type EntryDetail } from '../../../agentKnowledgeApi'
import { ApiError } from '../../../api'
import { describe } from '../../../lib'
import { refreshFailure } from './knowledgeWords'
import { characters, type FieldErrors } from './rules'
import type { SaveState } from './SaveBar'
import { useAttempt } from './useAttempt'

type Draft = Required<EntryChange>
export const ANSWER_MAX = 1500
const TOPIC_MAX = 200
const KEYWORDS_MOST = 12
const KEYWORD_MAX = 40
// The limit is said again when the service refuses one of these.
const LIMITS: FieldErrors = {
  topic: 'At most 200 characters.',
  keywords: 'At most 12 keywords, each up to 40 characters.',
}

function entryProblems(c: EntryChange): FieldErrors {
  const out: FieldErrors = {}
  const answer = c.answer === undefined ? 1 : characters(c.answer.trim())
  if (answer < 1 || answer > ANSWER_MAX) out.answer = 'From 1 to 1500 characters.'
  if (characters((c.correct_text ?? '').trim()) > ANSWER_MAX) out.correct_text = 'At most 1500 characters.'
  if (characters((c.topic ?? '').trim()) > TOPIC_MAX) out.topic = LIMITS.topic ?? ''
  const words = c.keywords ?? []
  if (words.length > KEYWORDS_MOST || words.some((w) => characters(w) > KEYWORD_MAX)) out.keywords = LIMITS.keywords ?? ''
  return out
}

const draftOf = (e: EntryDetail): Draft => ({
  answer: e.answer, verdict: e.verdict, correct_text: e.correct_text, locked: e.locked, topic: e.topic ?? '', keywords: e.keywords ?? [],
})

// Only what was changed is sent.
function changes(entry: EntryDetail, draft: Draft): EntryChange {
  const before = draftOf(entry)
  return Object.fromEntries(Object.entries(draft).filter(([k, v]) => JSON.stringify(before[k as keyof Draft]) !== JSON.stringify(v)))
}

export type EntryState = SaveState & {
  entry: EntryDetail | null
  draft: Draft | null
  error: string | null
  missing: boolean
  refreshing: boolean
  refreshError: string | null
  edit: (change: EntryChange) => void
  refresh: () => Promise<void>
}

export function useEntry(id: string): EntryState {
  const [entry, setEntry] = useState<EntryDetail | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [missing, setMissing] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [refreshError, setRefreshError] = useState<string | null>(null)
  const { busy, fields, failure, attempt, clear } = useAttempt()
  const reload = useCallback(() => {
    setError(null)
    agentKnowledge.get(id).then(
      (e) => {
        setEntry(e)
        setDraft(draftOf(e))
        clear()
      },
      (e: unknown) => {
        setMissing(e instanceof ApiError && e.status === 404)
        setError(describe(e))
      },
    )
  }, [id, clear])
  useEffect(reload, [reload])
  const edit = (change: EntryChange) => {
    clear()
    setDraft((d) => d && { ...d, ...change })
  }
  const save = () => (entry && draft ? attempt(() => agentKnowledge.change(entry.id, changes(entry, draft)), reload, entryProblems(changes(entry, draft))) : null)
  const refresh = async () => {
    if (!entry) return
    setRefreshing(true)
    setRefreshError(null)
    try {
      await agentKnowledge.refresh(entry.id)
      reload()
    } catch (e) {
      setRefreshError(e instanceof ApiError && e.status === 409 ? 'This entry is locked, so it is not checked again.' : refreshFailure(describe(e)))
    }
    setRefreshing(false)
  }
  const refused = Object.fromEntries(Object.entries(fields).map(([k, v]) => [k, LIMITS[k] ?? v]))
  const dirty = !!entry && !!draft && Object.keys(changes(entry, draft)).length > 0
  const discard = () => entry && setDraft(draftOf(entry))
  return { entry, draft, error, missing, refreshing, dirty, busy, conflict: false, fields: refused, failure, refreshError, edit, save, discard, reload, refresh }
}
