// Ads reports by id: the list and one report. The same pages serve the
// advertiser, a bot's owner and (with admin) the operator; the server decides
// what each may see and leaves hidden parts out.
import { useState } from 'react'
import { Moment } from '../components/Moment'
import { Download } from 'lucide-react'
import { PAGE, reportsApi, type Gap, type Report, type ReportRow, type Stay } from '../adReportsApi'
import { Bars } from '../chart'
import { useT } from '../i18n'
import { describe, fromLocalInput, Link, n, navigate, toLocalInput, useLoad, when } from '../lib'
import { Button, Card, CardHeader, CopyField, DataTable, EmptyState, ErrorState, Field, LinkButton, Notice, PageHeader, Pagination, SearchBox, Skeleton, Stat, StatusChip, Switch, TextInput, useToast, type Tone } from '../ui'
import { AdsLayout } from './admin/ads/Layout'
import { downloadCsv } from './admin/p3-a-csv'
import '../styles/pages/ad-reports.css'

type Api = ReturnType<typeof reportsApi>

const STATE: Record<Report['state'], { tone: Tone; label: string }> = {
  running: { tone: 'ok', label: 'Running' },
  waiting: { tone: 'warn', label: 'Waiting' },
  ended: { tone: 'neutral', label: 'Ended' },
}
const REASON: Record<string, string> = {
  members: 'Member limit reached',
  viewers: 'View limit reached',
  time: 'End time reached',
  manual: 'Ended by hand',
  removed: 'Removed',
  finished: 'Its time on the channel is over',
  not_sent: 'Not sent',
  bot_left: 'The bot left the channel',
}
const SECTIONS: [string, string][] = [
  ['times', 'Start and end times'],
  ['viewers', 'Views'],
  ['members', 'Member count'],
  ['remaining', 'Left to the limit'],
  ['left', 'Leaves'],
  ['chart', 'Daily chart'],
]

function State({ r }: { r: { state: Report['state']; end_reason?: string } }) {
  const { t } = useT()
  const s = STATE[r.state]
  return (
    <span className="rp-state">
      <StatusChip tone={s.tone}>{t(s.label)}</StatusChip>
      {r.end_reason && <span className="hint">{t(REASON[r.end_reason] ?? r.end_reason)}</span>}
    </span>
  )
}

function Rows({ rows, base, caption }: { rows: ReportRow[]; base: string; caption: string }) {
  const { t } = useT()
  return (
    <DataTable
      caption={caption}
      rows={rows}
      rowKey={(r) => r.id}
      href={(r) => `${base}/${r.id}`}
      empty={<EmptyState title={t('No report yet')} />}
      columns={[
        { key: 'label', header: t('Campaign'), primary: true, cell: (r) => <><bdi>{r.label}</bdi>{r.run > 1 && <span className="hint"> · {t('Run {n}', { n: n(r.run) })}</span>}</> },
        { key: 'id', header: t('Report id'), cell: (r) => <bdi dir="ltr" className="rp-id">{r.id}</bdi> },
        { key: 'state', header: t('Status'), status: true, cell: (r) => <State r={r} /> },
        { key: 'at', header: t('Started'), cell: (r) => when(r.started_at, 'date') },
      ]}
    />
  )
}

function Sections({ api }: { api: Api }) {
  const { t } = useT()
  const toast = useToast()
  const [v, reload, set] = useLoad(api.sections, [])
  if (v.state !== 'ok') return v.state === 'error' ? <ErrorState error={v.error} onRetry={reload} /> : null
  const hidden = v.data.hidden
  return (
    <Card as="section">
      <CardHeader title={t('What advertisers and bot owners see')} lead={t('A part switched off is not sent to them. Nobody but an operator ever sees people.')} />
      <div className="rp-ticks">
        {SECTIONS.map(([key, label]) => (
          <Switch
            key={key}
            label={t(label)}
            checked={!hidden.includes(key)}
            onChange={(on) =>
              void api.saveSections(on ? hidden.filter((h) => h !== key) : [...hidden, key]).then(set, (e) => toast('error', t(describe(e))))
            }
          />
        ))}
      </div>
    </Card>
  )
}

function List({ admin, instance }: { admin: boolean; instance?: string }) {
  const { t } = useT()
  const api = reportsApi(admin)
  const [q, setQ] = useState('')
  const [page, setPage] = useState(1)
  // "/reports?campaign=7" is a campaign card's report button.
  const campaign = new URLSearchParams(window.location.hash.split('?')[1]).get('campaign') ?? undefined
  const base = admin ? '/admin/ads/reports' : '/reports'
  const [v, reload] = useLoad(async () => {
    const list = await api.list(q, (page - 1) * PAGE, instance, campaign)
    // one run only: open it, without leaving the list in the way back
    if (campaign && !q && list.total === 1 && list.items[0]) window.location.replace(`#${base}/${list.items[0].id}`)
    return list
  }, [q, page, admin, instance, campaign])
  return (
    <div className="stack">
      <SearchBox value={q} onSearch={(x) => { setQ(x); setPage(1) }} label={t('Search reports')} placeholder={t('Report id or campaign name')} />
      {v.state === 'loading' ? (
        <Skeleton.List rows={4} />
      ) : v.state === 'error' ? (
        <ErrorState error={v.error} onRetry={reload} />
      ) : (
        <>
          <Rows rows={v.data.items} base={base} caption={t('Ad reports')} />
          {v.data.total > PAGE && <Pagination page={page} pageSize={PAGE} total={v.data.total} onPage={setPage} />}
        </>
      )}
      {admin && <Sections api={api} />}
    </div>
  )
}

export function AdReportsPage({ instance }: { instance?: string }) {
  const { t } = useT()
  return (
    <>
      <PageHeader
        title={t('Ad reports')}
        back={instance ? { to: `/bots/${encodeURIComponent(instance)}`, label: t('Bot') } : { to: '/advertise', label: t('Advertise') }}
      />
      <List admin={false} instance={instance} />
    </>
  )
}

export function AdminAdReportsPage() {
  const { t } = useT()
  return (
    <AdsLayout lead={t('Every campaign, and every bot or channel it was on, has a report id.')}>
      <List admin />
    </AdsLayout>
  )
}

function Outage({ gap }: { gap: Gap }) {
  const { t } = useT()
  return (
    <Notice tone="warn">
      {gap.returned_at
        ? t('The bot is back and is checking people again: {done} of {total}.', { done: n(gap.done), total: n(gap.total) })
        : t('The bot is out of this channel; the numbers are valid up to {time}.', { time: when(gap.valid_until) })}
      {gap.by_user ? ' ' + t('Removed by {name}.', { name: gap.by_user }) : ''}
    </Notice>
  )
}

function Figures({ r }: { r: Report }) {
  const { t } = useT()
  const figures: [string, number | null | undefined][] = [
    ['Views', r.viewers],
    ['Members gained', r.joined],
    ['Still members', r.still_in],
    ['Left the channel', r.left],
    ['Members to the limit', r.remaining?.members],
    ['Views to the limit', r.remaining?.viewers],
  ]
  return (
    <div className="rp-tiles">
      {figures.map(([label, v]) => (v === undefined || v === null ? null : <Stat key={label} tone="plain" label={t(label)} value={n(v)} />))}
      {r.unavailable?.includes('viewers') && <Stat tone="plain" text label={t('Views')} value={t('Not available')} />}
    </div>
  )
}

function Facts({ rows }: { rows: [string, string | null | undefined][] }) {
  const { t } = useT()
  return (
    <dl className="rp-facts">
      {rows.map(([label, value]) =>
        value ? (
          <div key={label}>
            <dt>{t(label)}</dt>
            <dd>{value}</dd>
          </div>
        ) : null,
      )}
    </dl>
  )
}

function duration(seconds: number, t: ReturnType<typeof useT>['t']): string {
  const d = Math.floor(seconds / 86400)
  const h = Math.floor((seconds % 86400) / 3600)
  if (d > 0) return t('{d} days {h} hours', { d: n(d), h: n(h) })
  return t('{h} hours {m} minutes', { h: n(h), m: n(Math.floor((seconds % 3600) / 60)) })
}

function Post({ r }: { r: Report }) {
  const { t } = useT()
  const p = r.post
  if (!p) return null
  return (
    <Card as="section">
      <CardHeader title={t('The post in {chat}', { chat: p.chat })} lead={t('Telegram does not tell bots how many saw a post, or that an admin deleted it by hand.')} />
      {p.text && <p className="rp-text">{p.text}</p>}
      {p.photo && <p className="hint">{t('The post had a picture.')}</p>}
      <Facts
        rows={[
          ['Planned', when(p.planned_at)],
          ['Sent at', p.sent_at && when(p.sent_at)],
          ['Removed at', p.removed_at && when(p.removed_at)],
          ['Times sent', n(p.sends)],
          ['Time on the channel', p.sent_at ? duration(p.seconds, t) : null],
          ['Time remaining', p.remaining_seconds > 0 ? duration(p.remaining_seconds, t) : null],
          ['Known only up to', p.lost_at && when(p.lost_at)],
        ]}
      />
      {p.link && (
        <LinkButton external href={p.link} variant="secondary" size="sm">
          {t('Open the post')}
        </LinkButton>
      )}
    </Card>
  )
}

// Day and month only: a year on every bar does not fit, and reads backwards
// inside the chart's left-to-right axis.
const dayMonth = new Intl.DateTimeFormat('fa-IR-u-ca-persian-nu-latn', { month: '2-digit', day: '2-digit', timeZone: 'Asia/Tehran' })

function Chart({ r }: { r: Report }) {
  const { t, lang } = useT()
  const days = r.chart ?? []
  const shown = days.slice(-30)
  const metric: 'joined' | 'views' = r.joined === undefined ? 'views' : 'joined'
  return (
    <Card as="section">
      <CardHeader title={metric === 'joined' ? t('Joins per day') : t('Views per day')} />
      <Bars
        ariaLabel={metric === 'joined' ? t('Joins per day') : t('Views per day')}
        emptyText={t('Nothing has been recorded yet.')}
        format={(x) => n(x)}
        height={160}
        items={shown.map((d) => ({ label: lang === 'fa' ? dayMonth.format(new Date(d.day + 'T12:00:00+03:30')) : d.day.slice(5), value: d[metric] }))}
      />
      {r.gaps?.length ? (
        <ul className="rp-gaps">
          {r.gaps.map((g) => (
            <li key={g.valid_until}>
              {t('Not seen from {from} to {to}', { from: when(g.valid_until), to: g.returned_at ? when(g.returned_at) : t('now') })}
            </li>
          ))}
        </ul>
      ) : null}
    </Card>
  )
}

const weekAhead = () => new Date(Date.now() + 7 * 86400e3)

function Limits({ api, admin, r, reload }: { api: Api; admin: boolean; r: Report; reload: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const [v] = useLoad(() => api.limits(r.id), [r.id])
  const [draft, setDraft] = useState<{ members?: string; viewers?: string; start?: string; end?: string }>({})
  const [busy, setBusy] = useState(false)
  if (v.state !== 'ok') return null
  const l = v.data
  const ended = !!l.ended_at
  // an ended campaign starts again; a time that has passed is not offered back
  const past = (iso: string | null) => ended && !!iso && new Date(iso).getTime() <= Date.now()
  const members = draft.members ?? (l.max_members ? String(l.max_members) : '')
  const viewers = draft.viewers ?? (l.max_viewers ? String(l.max_viewers) : '')
  const start = draft.start ?? (past(l.start_at) ? '' : toLocalInput(l.start_at))
  const end = draft.end ?? (past(l.end_at) ? '' : toLocalInput(l.end_at))
  const count = (s: string) => Math.max(0, Math.floor(Number(s) || 0))
  async function save() {
    setBusy(true)
    try {
      const saved = await api.saveLimits(r.id, { ...l, max_members: count(members), max_viewers: count(viewers), start_at: fromLocalInput(start), end_at: fromLocalInput(end) })
      toast('ok', saved.report_id ? t('Started again') : t('Saved'))
      if (saved.report_id) navigate(`${admin ? '/admin/ads/reports' : '/reports'}/${saved.report_id}`)
      else reload()
    } catch (e) {
      toast('error', t(describe(e)))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card as="section">
      <CardHeader
        title={t('Limits')}
        lead={t('Empty means no limit. The first one reached ends the campaign once; members already counted are still paid, and ending it returns the rest.')}
      />
      {ended && (
        <Notice tone="info">
          {t('This campaign reached a limit. The rest of the budget returns when you end the campaign. Starting again opens a new report: members, views and limits count from then, and nobody is paid for twice.')}
        </Notice>
      )}
      <div className="rp-limits">
        {r.kind === 'join' && (
          <Field label={t('Most members')}>
            <TextInput ltr inputMode="numeric" value={members} onChange={(e) => setDraft({ ...draft, members: e.target.value })} />
          </Field>
        )}
        <Field label={t('Most views')}>
          <TextInput ltr inputMode="numeric" value={viewers} onChange={(e) => setDraft({ ...draft, viewers: e.target.value })} />
        </Field>
        <Moment suggest={weekAhead} label={t('Start time')} empty={t('Starts now')} value={start} onChange={(start) => setDraft({ ...draft, start })} />
        <Moment suggest={weekAhead} label={t('End time')} empty={t('No end time')} value={end} onChange={(end) => setDraft({ ...draft, end })} />
      </div>
      <div>
        <Button size="sm" loading={busy} onClick={() => void save()}>
          {ended ? t('Start again') : t('Save limits')}
        </Button>
      </div>
    </Card>
  )
}

function People({ api, id }: { api: Api; id: string }) {
  const { t } = useT()
  const toast = useToast()
  const [q, setQ] = useState('')
  const [page, setPage] = useState(1)
  const [v, reload] = useLoad(() => api.users(id, q, (page - 1) * PAGE), [id, q, page])
  const state = (s: Stay) => (s.void ? t('Not counted') : s.in ? t('Inside') : t('Left'))
  async function csv() {
    try {
      const all = await api.users(id, q, 0, true)
      downloadCsv(
        `report-${id}.csv`,
        [t('User id'), t('Joined at'), t('Left at'), t('Approximate'), t('Seconds counted'), t('Source'), t('Status')],
        all.items.map((s) => [s.user_id, s.joined_at, s.left_at, s.left_approx ? '1' : '', s.seconds, s.source, state(s)]),
      )
      if (all.total > all.items.length) toast('ok', t('Only the newest {n} rows are in the file.', { n: n(all.items.length) }))
    } catch (e) {
      toast('error', t(describe(e)))
    }
  }
  return (
    <Card as="section">
      <CardHeader
        title={t('People')}
        action={
          <Button size="sm" variant="secondary" icon={Download} onClick={() => void csv()}>
            {t('CSV')}
          </Button>
        }
      />
      <SearchBox value={q} onSearch={(x) => { setQ(x); setPage(1) }} label={t('User id')} />
      {v.state === 'loading' ? (
        <Skeleton.List rows={3} />
      ) : v.state === 'error' ? (
        <ErrorState error={v.error} onRetry={reload} />
      ) : (
        <>
          <DataTable
            caption={t('People')}
            rows={v.data.items}
            rowKey={(s) => `${s.user_id}-${s.joined_at}`}
            empty={<EmptyState title={t('Nobody yet')} />}
            columns={[
              { key: 'user', header: t('User id'), primary: true, cell: (s) => <bdi dir="ltr">{s.user_id}</bdi> },
              { key: 'state', header: t('Status'), status: true, cell: (s) => <StatusChip tone={s.void ? 'warn' : s.in ? 'ok' : 'neutral'}>{state(s)}</StatusChip> },
              { key: 'in', header: t('Joined at'), cell: (s) => when(s.joined_at) },
              { key: 'out', header: t('Left at'), cell: (s) => (s.left_at ? (s.left_approx ? '≈ ' : '') + when(s.left_at) : '') },
              { key: 'time', header: t('Time counted'), cell: (s) => duration(s.seconds, t) },
              { key: 'source', header: t('Source'), cell: (s) => <bdi dir="ltr" className="rp-id">{s.source}</bdi> },
            ]}
          />
          {v.data.total > PAGE && <Pagination page={page} pageSize={PAGE} total={v.data.total} onPage={setPage} />}
        </>
      )}
    </Card>
  )
}

function One({ admin, id }: { admin: boolean; id: string }) {
  const { t } = useT()
  const toast = useToast()
  const api = reportsApi(admin)
  const [v, reload, set] = useLoad(() => api.get(id), [id, admin])
  const base = admin ? '/admin/ads/reports' : '/reports'
  if (v.state !== 'ok') {
    return (
      <>
        <PageHeader title={t('Report')} back={{ to: base, label: t('Ad reports') }} />
        {v.state === 'loading' ? <Skeleton.Page /> : <ErrorState error={v.error} onRetry={reload} />}
      </>
    )
  }
  const r = v.data
  const at = r.times
  return (
    <>
      <PageHeader title={<bdi>{r.label}</bdi>} back={{ to: base, label: t('Ad reports') }} />
      <div className="stack rp">
        <p className="rp-head">
          <bdi dir="ltr" className="rp-id">{r.id}</bdi>
          <State r={r} />
          {r.run > 1 && <span className="hint">{t('Run {n}', { n: n(r.run) })}</span>}
          {r.instance && <Link to={base}>{t('All reports')}</Link>}
        </p>
        {r.closed && (
          <Notice tone="info">
            {t('An earlier run of this campaign, as it stood when the next one began.')}{' '}
            {r.can_share && !admin && <Link to={`/reports?campaign=${r.campaign}`}>{t('All runs')}</Link>}
          </Notice>
        )}
        {r.outage && <Outage gap={r.outage} />}
        <Figures r={r} />
        {at && (
          <Card as="section">
            <Facts
              rows={[
                ['Started', when(at.started_at)],
                ['Start time', at.start_at && when(at.start_at)],
                ['End time', at.end_at && when(at.end_at)],
                ['Ended at', at.ended_at && when(at.ended_at)],
              ]}
            />
          </Card>
        )}
        <Post r={r} />
        {r.chart && <Chart r={r} />}
        {r.parts.length > 0 && (
          <Card as="section">
            <CardHeader title={t('By bot and channel')} />
            <Rows rows={r.parts} base={base} caption={t('By bot and channel')} />
          </Card>
        )}
        {r.users && <People api={api} id={r.id} />}
        {r.can_share && !r.instance && !r.closed && <Limits api={api} admin={admin} r={r} reload={reload} />}
        {r.can_share && (
          <Card as="section">
            <Switch
              label={t('Shared read-only report')}
              hint={t('Whoever opens the ads bot with this link sees the figures, and no person.')}
              checked={r.shared}
              onChange={(on) => void api.share(r.id, on).then(set, (e) => toast('error', t(describe(e))))}
            />
            {r.shared && <CopyField value={r.share_url ?? `/start r_${r.id}`} />}
          </Card>
        )}
      </div>
    </>
  )
}

export function AdReportPage({ id }: { id: string }) {
  return <One key={id} admin={false} id={id} />
}

export function AdminAdReportPage({ id }: { id: string }) {
  return <One key={id} admin id={id} />
}
