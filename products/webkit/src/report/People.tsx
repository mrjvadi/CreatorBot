// The people of a run, one row for each stay, with search by id and a CSV.

import { useState } from 'react'
import { Download } from 'lucide-react'
import { useT } from '../i18n'
import { useLoad, when } from '../lib'
import { Empty, Notice, Skeleton } from '../ui'
import type { ReportApi, Stay } from './api'
import { duration } from './duration'
import { Pager } from './ReportsPage'

function Row({ s }: { s: Stay }) {
  const { t } = useT()
  return (
    <li className="code-row">
      <div className="grow">
        <div className="title">
          <bdi dir="ltr">{s.user_id}</bdi>
        </div>
        <div className="meta">
          <span className={'pill' + (s.in ? ' ok' : '')}>{t(s.in ? 'Is a member' : 'Has left')}</span>
          {s.joined_at && <span>{t('Joined: {time}', { time: when(s.joined_at) })}</span>}
          {s.left_at && <span>{t(s.left_approx ? 'Left about: {time}' : 'Left: {time}', { time: when(s.left_at) })}</span>}
          {s.left_in_gap && <span className="pill warn">{t('While the bot was out; the time is unknown')}</span>}
          {s.seconds !== undefined && <span>{s.approx ? t('About {d}', { d: duration(s.seconds, t) }) : duration(s.seconds, t)}</span>}
          {s.source === 'recheck' && <span className="pill">{t('Found by re-check')}</span>}
        </div>
      </div>
    </li>
  )
}

export function People({ api, id }: { api: ReportApi; id: string }) {
  const { t } = useT()
  const [q, setQ] = useState('')
  const [offset, setOffset] = useState(0)
  const [list, reload] = useLoad(() => api.users(id, q, offset), [id, q, offset])
  return (
    <section className="report-people">
      <h2>{t('People')}</h2>
      <div className="open-run">
        <input
          className="ltr"
          inputMode="numeric"
          value={q}
          onChange={(e) => {
            setQ(e.target.value.replace(/\D/g, ''))
            setOffset(0)
          }}
          placeholder={t('Telegram ID')}
          aria-label={t('Telegram ID')}
        />
        <a className="btn secondary" href={`api/runs/${encodeURIComponent(id)}/users.csv`} download>
          <Download aria-hidden /> CSV
        </a>
      </div>
      {list.state === 'loading' && <Skeleton rows={2} />}
      {list.state === 'error' && (
        <Notice kind="error" retry={reload}>
          {t(list.error)}
        </Notice>
      )}
      {list.state === 'ok' && list.data.items.length === 0 && <Empty title={t(q ? 'Nothing found' : 'Nobody has joined yet')} />}
      {list.state === 'ok' && list.data.items.length > 0 && (
        <>
          <ul className="card pad-0">
            {list.data.items.map((s) => (
              <Row key={`${s.user_id}-${s.joined_at ?? ''}`} s={s} />
            ))}
          </ul>
          <Pager offset={offset} count={list.data.items.length} total={list.data.total} onChange={setOffset} />
        </>
      )}
    </section>
  )
}
