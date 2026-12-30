// The limits of one button, inside its edit form. The form owns the draft and
// saves it with its own Save button.

import { useState } from 'react'
import { BarChart3, RotateCcw } from 'lucide-react'
import { useT } from '../i18n'
import { fromLocalInput, Link, toLocalInput } from '../lib'
import { DateTimeField, Field } from '../ui'
import type { Limits, ReportApi } from './api'

export type LimitsDraft = { members: string; viewers: string; start: string; end: string }

const blank: LimitsDraft = { members: '', viewers: '', start: '', end: '' }

export function draftOf(l: Limits): LimitsDraft {
  return { members: l.max_members ? String(l.max_members) : '', viewers: l.max_viewers ? String(l.max_viewers) : '', start: toLocalInput(l.start_at), end: toLocalInput(l.end_at) }
}

export function limitsOf(d: LimitsDraft): Limits {
  return { max_members: Number(d.members) || 0, max_viewers: Number(d.viewers) || 0, start_at: fromLocalInput(d.start), end_at: fromLocalInput(d.end) }
}

/** The draft of subject's limits: null until they are read, or when it has no running report. */
export function useLimits(api: ReportApi, subject: string) {
  const [state, setState] = useState<{ runId: string; draft: LimitsDraft; stored: LimitsDraft } | null>(null)
  const [asked, setAsked] = useState('')
  if (asked !== subject) {
    setAsked(subject)
    api.limits(subject).then(
      (r) => setState({ runId: r.run_id, draft: draftOf(r.limits), stored: draftOf(r.limits) }),
      () => setState(null),
    )
  }
  return {
    runId: state?.runId ?? '',
    draft: state?.draft ?? blank,
    ready: state !== null,
    set: (draft: LimitsDraft) => setState((s) => s && { ...s, draft }),
    /** Saves the draft when it was changed. */
    save: async () => {
      if (state && JSON.stringify(state.draft) !== JSON.stringify(state.stored)) await api.setLimits(subject, limitsOf(state.draft))
    },
  }
}

/** members is false where the form already has its own member cap field. */
export function LimitsBlock({ limits, onRestart, base = '/reports', members = true }: { limits: ReturnType<typeof useLimits>; onRestart: () => void; base?: string; members?: boolean }) {
  const { t } = useT()
  const d = limits.draft
  const number = (key: 'members' | 'viewers', label: string) => (
    <Field label={t(label)}>
      <input className="ltr" inputMode="numeric" value={d[key]} placeholder={t('No cap')} onChange={(e) => limits.set({ ...d, [key]: e.target.value.replace(/\D/g, '').slice(0, 9) })} />
    </Field>
  )
  if (!limits.ready) return null
  return (
    <fieldset className="limits">
      <legend>{t('Lock limits')}</legend>
      <p className="muted small">{t('The first limit reached switches this lock off. Empty means no limit.')}</p>
      <div className="limits-numbers">
        {members && number('members', 'Member limit')}
        {number('viewers', 'Viewer limit')}
      </div>
      <DateTimeField label={t('Start time')} summary="Start time" value={d.start} onChange={(start) => limits.set({ ...d, start })} emptyText={t('Starts now')} />
      <DateTimeField label={t('End time')} value={d.end} onChange={(end) => limits.set({ ...d, end })} emptyText={t('No end time')} />
      <div className="actions">
        <Link to={`${base}/${limits.runId}`} className="btn secondary">
          <BarChart3 aria-hidden /> {t('Report')} <bdi dir="ltr">{limits.runId}</bdi>
        </Link>
        <button type="button" className="secondary" onClick={onRestart}>
          <RotateCcw aria-hidden /> {t('Start a new report')}
        </button>
      </div>
    </fieldset>
  )
}
