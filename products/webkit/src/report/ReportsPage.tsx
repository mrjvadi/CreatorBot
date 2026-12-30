// «گزارش‌ها»: every run, newest first; open one by its id; choose what a report
// shows.

import { useState, type ReactNode } from 'react'
import { BarChart3, Search } from 'lucide-react'
import type { Call } from '../api'
import { useT } from '../i18n'
import { describe, Link, n, navigate, useLoad, when } from '../lib'
import { Empty, Notice, PageHead, Skeleton, Switch, useToast } from '../ui'
import { createReportApi, type ReportApi, type RunSummary } from './api'
import { REASONS, SECTIONS, STATES } from './words'
import './report.css'

function OpenById({ base }: { base: string }) {
  const { t } = useT()
  const [id, setId] = useState('')
  return (
    <form
      className="open-run"
      onSubmit={(e) => {
        e.preventDefault()
        if (id.trim()) navigate(`${base}/${encodeURIComponent(id.trim().toUpperCase())}`)
      }}
    >
      <input className="ltr" value={id} onChange={(e) => setId(e.target.value)} placeholder="J7K2QX" maxLength={6} aria-label={t('Report ID')} />
      <button type="submit" className="secondary" disabled={id.trim().length !== 6}>
        <Search aria-hidden /> {t('Open by ID')}
      </button>
    </form>
  )
}

function RunRow({ run, base }: { run: RunSummary; base: string }) {
  const { t } = useT()
  const state = STATES[run.state]
  return (
    <Link to={`${base}/${run.id}`} className="code-row run-row">
      <span className="row-ico" aria-hidden>
        <BarChart3 />
      </span>
      <div className="grow">
        <div className="title">{run.label}</div>
        <div className="meta">
          <span className={'pill' + state.tone}>{t(state.label)}</span>
          {run.end_reason && <span>{t(REASONS[run.end_reason] ?? run.end_reason)}</span>}
          {run.valid_until && <span className="pill warn">{t('Bot is out of the channel')}</span>}
          {run.joined !== undefined && <span>{t('{n} joined', { n: n(run.joined) })}</span>}
          {run.viewers !== undefined && <span>{t('{n} saw it', { n: n(run.viewers) })}</span>}
          {run.started_at && <span>{when(run.started_at)}</span>}
          <bdi dir="ltr">{run.id}</bdi>
        </div>
      </div>
    </Link>
  )
}

function Visibility({ api }: { api: ReportApi }) {
  const { t } = useT()
  const toast = useToast()
  const [list, , set] = useLoad(() => api.sections(), [])
  if (list.state !== 'ok') return null
  const change = (key: string, on: boolean) => api.setSection(key, on).then(set, (e) => toast('error', t(describe(e))))
  return (
    <details className="card report-settings">
      <summary>{t('What a report shows')}</summary>
      <p className="muted small">{t('A hidden part is not sent at all; recording goes on.')}</p>
      {list.data.items.map((s) => (
        <Switch key={s.key} label={t(SECTIONS[s.key] ?? s.key)} checked={s.on} onChange={(on) => void change(s.key, on)} />
      ))}
    </details>
  )
}

export function ReportsPage({ call, base = '/reports', sub = 'Each time a lock is on has its own report and ID.', children }: { call: Call; base?: string; sub?: string; children?: ReactNode }) {
  const { t } = useT()
  const api = createReportApi(call)
  const [offset, setOffset] = useState(0)
  const [list, reload] = useLoad(() => api.runs(offset), [offset])
  return (
    <div className="reports">
      <PageHead title={t('Reports')} sub={t(sub)} />
      <OpenById base={base} />
      {list.state === 'loading' && <Skeleton rows={3} />}
      {list.state === 'error' && (
        <Notice kind="error" retry={reload}>
          {t(list.error)}
        </Notice>
      )}
      {list.state === 'ok' && list.data.items.length === 0 && <Empty title={t('No report yet')} icon={BarChart3} />}
      {list.state === 'ok' && list.data.items.length > 0 && (
        <>
          <div className="card pad-0">
            {list.data.items.map((r) => (
              <RunRow key={r.id} run={r} base={base} />
            ))}
          </div>
          <Pager offset={offset} count={list.data.items.length} total={list.data.total} onChange={setOffset} />
        </>
      )}
      {children}
      <Visibility api={api} />
    </div>
  )
}

const PAGE = 50

export function Pager({ offset, count, total, onChange }: { offset: number; count: number; total: number; onChange: (o: number) => void }) {
  const { t } = useT()
  if (total <= count && offset === 0) return null
  return (
    <div className="actions">
      <button type="button" className="secondary" disabled={offset === 0} onClick={() => onChange(Math.max(0, offset - PAGE))}>
        {t('Previous')}
      </button>
      <button type="button" className="secondary" disabled={offset + count >= total} onClick={() => onChange(offset + PAGE)}>
        {t('Next')}
      </button>
    </div>
  )
}
