// The page's data: the texts in force, the unsaved drafts and the server's
// rendering of them.

import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiError } from '../api'
import { describe } from '../lib/load'
import type { Edit, Preset, Preview, TextsApi, View } from './api'
import { changes, saved, withDraft, type Drafts } from './edit'

const DEBOUNCE_MS = 450
const RETRY_MS = 3000

export function useTexts(api: TextsApi) {
  const [view, setView] = useState<View>()
  const [error, setError] = useState('')
  const [drafts, setDrafts] = useState<Drafts>({})

  const reload = useCallback(() => {
    setError('')
    api.load().then(setView, (e) => setError(describe(e)))
  }, [api])
  useEffect(reload, [reload])

  const edit = useCallback((key: string, e: Edit) => void (view && setDrafts((d) => withDraft(view, d, key, e))), [view])
  const current = useCallback((key: string): Edit => drafts[key] ?? (view ? saved(view, key) : { value: null, hidden: false }), [drafts, view])

  const dirty = Object.keys(drafts).length > 0
  useEffect(() => {
    if (!dirty) return
    const warn = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [dirty])

  return { view, setView, error, reload, drafts, setDrafts, edit, current, dirty }
}

/** The server's rendering of the drafts, debounced; an answer that arrives late is dropped. */
export function usePreview(api: TextsApi, view: View | undefined, drafts: Drafts, preset: Preset) {
  const [preview, setPreview] = useState<Preview>()
  const [failed, setFailed] = useState('')
  const [again, setAgain] = useState(0)
  const latest = useRef(0)
  useEffect(() => {
    if (!view) return
    const seq = ++latest.current
    let retry: number | undefined
    const wait = window.setTimeout(() => {
      api.preview(changes(drafts), preset).then(
        (p) => {
          if (seq !== latest.current) return
          setPreview(p)
          setFailed('')
        },
        (e) => {
          if (seq !== latest.current) return
          if (e instanceof ApiError && e.status === 429) retry = window.setTimeout(() => setAgain((n) => n + 1), RETRY_MS)
          else setFailed(describe(e))
        },
      )
    }, preview ? DEBOUNCE_MS : 0)
    return () => {
      window.clearTimeout(wait)
      window.clearTimeout(retry)
    }
    // preview is read only to skip the delay the first time.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [api, view, drafts, preset, again])
  return { preview, failed }
}
