// One report, opened by its id.

import { DoorOpen, Eye, Target, UserCheck, UserPlus } from 'lucide-react'
import type { Call } from '../api'
import { useT } from '../i18n'
import { describe, n, useLoad, when } from '../lib'
import { CopyButton, Notice, PageHead, Skeleton, StatTile, Switch, useToast } from '../ui'
import { createReportApi, type Gap, type Report, type ReportApi } from './api'
import { DailyChart } from './DailyChart'
import { People } from './People'
import { Parts, Posts } from './Posts'
import { REASONS, STATES } from './words'
import './report.css'

function Outage({ gap }: { gap: Gap }) {
  const { t } = useT()
  return (
    <Notice kind="warn">
      {gap.returned_at ? (
        <>
          {t('The bot is back and is checking people again: {done} of {total}.', { done: n(gap.done), total: n(gap.total) })}
          <progress value={gap.done} max={Math.max(gap.total, 1)} aria-label={t('Re-check progress')} />
        </>
      ) : (
        t('The bot is out of this channel; the numbers are valid up to {time}. Make it an admin again to check people again.', { time: when(gap.valid_until) })
      )}
    </Notice>
  )
}

function Figures({ r }: { r: Report }) {
  const { t } = useT()
  const rem = r.remaining
  return (
    <div className="report-tiles">
      {r.viewers !== undefined && <StatTile icon={Eye} label={t('Saw the button')} value={n(r.viewers)} note={r.shows !== undefined ? t('{n} showings', { n: n(r.shows) }) : undefined} />}
      {r.joined !== undefined && <StatTile icon={UserPlus} tone="teal" label={t('Members gained')} value={n(r.joined)} />}
      {r.still_in !== undefined && <StatTile icon={UserCheck} tone="violet" label={t('Still members')} value={n(r.still_in)} />}
      {r.left !== undefined && <StatTile icon={DoorOpen} tone="amber" label={t('Left the channel')} value={n(r.left)} />}
      {rem && rem.members !== null && <StatTile icon={Target} label={t('Members to the limit')} value={n(rem.members)} />}
      {rem && rem.viewers !== null && <StatTile icon={Target} label={t('Views to the limit')} value={n(rem.viewers)} />}
    </div>
  )
}

// What the report cannot say, in small print: one line for each reason.
function Missing({ r }: { r: Report }) {
  const { t } = useT()
  const later = r.needs_update ?? []
  const lines: [string, string[]][] = [
    ['{list}: not available', (r.unavailable ?? []).filter((key) => !later.includes(key))],
    ['{list}: not available until the bot is updated or has this turned on', later],
    ['{list}: counted by the updated bots only', r.partial ?? []],
  ]
  return (
    <>
      {lines.map(
        ([line, keys]) =>
          keys.length > 0 && (
            <p key={line} className="report-missing">
              {t(line, { list: keys.map((key) => t('Figure ' + key)).join('، ') })}
            </p>
          ),
      )}
    </>
  )
}

function Times({ r }: { r: Report }) {
  const { t } = useT()
  const at = r.times
  if (!at) return null
  const rows: [string, string | null][] = [
    ['Started', at.started_at],
    ['Start time', at.start_at],
    ['End time', at.end_at],
    ['Ended at', at.ended_at],
    ['Counted since', at.counted_from === at.started_at ? null : at.counted_from],
  ]
  return (
    <dl className="card report-times">
      {rows.map(
        ([label, value]) =>
          value && (
            <div key={label}>
              <dt>{t(label)}</dt>
              <dd>{when(value)}</dd>
            </div>
          ),
      )}
    </dl>
  )
}

function Share({ api, r, reload }: { api: ReportApi; r: Report; reload: () => void }) {
  const { t } = useT()
  const toast = useToast()
  return (
    <div className="card">
      <Switch
        label={t('Shared read-only report')}
        hint={t('Whoever opens the bot with this link sees the figures, and no person.')}
        checked={r.shared}
        onChange={(on) => void api.share(r.id, on).then(reload, (e) => toast('error', t(describe(e))))}
      />
      {r.shared && (
        <p className="meta">
          <bdi dir="ltr">{r.share_url ?? `/start r_${r.id}`}</bdi> <CopyButton text={r.share_url ?? `/start r_${r.id}`} />
        </p>
      )}
    </div>
  )
}

export function ReportPage({ call, id, base = '/reports' }: { call: Call; id: string; base?: string }) {
  const { t } = useT()
  const api = createReportApi(call)
  const [report, reload] = useLoad(() => api.report(id), [id])
  const back = { to: base, label: t('Reports') }
  if (report.state !== 'ok') {
    return (
      <div className="reports">
        <PageHead title={t('Report')} back={back} />
        {report.state === 'loading' ? (
          <Skeleton rows={4} />
        ) : (
          <Notice kind="error" retry={reload}>
            {t(report.error)}
          </Notice>
        )}
      </div>
    )
  }
  const r = report.data
  const state = STATES[r.state]
  return (
    <div className="reports">
      <PageHead title={r.label} back={back}>
        <CopyButton text={r.id} label={r.id} />
      </PageHead>
      <p className="meta">
        <span className={'pill' + state.tone}>{t(state.label)}</span> {r.end_reason && <span>{t(REASONS[r.end_reason] ?? r.end_reason)}</span>}
      </p>
      {r.outage && <Outage gap={r.outage} />}
      {r.lost && (
        <Notice kind="warn">
          {t('{n} events were not recorded ({time}), so the figures may be lower than the truth.', { n: n(r.lost.events), time: when(r.lost.at) })}
          {r.lost.checking && ' ' + t('The members are being checked again.')}
        </Notice>
      )}
      <Figures r={r} />
      <Missing r={r} />
      <Times r={r} />
      {r.chart && <DailyChart days={r.chart} gaps={r.gaps ?? []} />}
      {r.parts && <Parts parts={r.parts} base={base} />}
      {r.posts && <Posts posts={r.posts} sends={r.sends ?? 0} />}
      {r.users && <People api={api} id={r.id} />}
      <Share api={api} r={r} reload={reload} />
    </div>
  )
}
