import { useState } from 'react'
import { Ban as BanIcon, ShieldCheck, ShieldOff } from 'lucide-react'
import { adminPublishers, type Ban, type JoinSample, type SourceVerification, type UserVerification } from '../../../publishersApi'
import { useT } from '../../../i18n'
import { Link, n } from '../../../lib'
import { AreaChart } from '../../../chart'
import { Button, Card, CardHeader, DataTable, DateText, EmptyState, ErrorState, LinkButton, Skeleton, StatusChip, Tabs, TextInput, useToast, type Column } from '../../../ui'
import { adsCall, useFail, useHashQuery, useLive } from '../shared'
import { AdsLayout } from './Layout'
import { BanDialog } from './BanDialog'
import { Reasons, LabelChip, delayText, isInstant, usePaged } from './pubParts'

// «صحت‌سنجی»: how trustworthy one traffic source (a bot, a channel, a group)
// or one user is, why, and the latest joins with their reaction delays.

export function AdsVerifyPage() {
  const { t } = useT()
  const [qs, setQs] = useHashQuery()
  const source = qs.get('source') ?? ''
  const user = qs.get('user') ?? ''
  const mode = user && !source ? 'user' : (qs.get('mode') ?? 'source')
  const value = mode === 'user' ? user : source
  const [draft, setDraft] = useState(value)
  const lead = t('How reliable a source or a user is, and why.')
  const go = () => setQs({ source: mode === 'source' ? draft.trim() || null : null, user: mode === 'user' ? draft.trim() || null : null, mode })
  return (
    <AdsLayout lead={lead}>
      <Card>
        <Tabs
          label={t('What to check')}
          value={mode}
          onChange={(m) => { setDraft(''); setQs({ mode: m, source: null, user: null }) }}
          items={[{ id: 'source', label: t('Source') }, { id: 'user', label: t('User') }]}
        />
        <form className="pub-lookup" noValidate onSubmit={(e) => { e.preventDefault(); go() }}>
          <TextInput ltr aria-label={mode === 'user' ? t('Telegram user id') : t('Source key')} inputMode={mode === 'user' ? 'numeric' : 'text'} value={draft} onChange={(e) => setDraft(e.target.value)} placeholder={mode === 'user' ? '123456789' : 'chan:-1001234567890'} />
          <Button type="submit" icon={ShieldCheck}>{t('Check')}</Button>
        </form>
        {mode === 'source' && <p className="muted small pub-hint">{t('A source is chan:<chat id>, grp:<chat id> or inst-<bot>.')}</p>}
      </Card>
      {value === '' ? <ActiveBans /> : mode === 'user' ? <UserView key={value} id={Number(value)} /> : <SourceView key={value} source={value} />}
    </AdsLayout>
  )
}

function history(t: ReturnType<typeof useT>['t'], h: { day: string; score: number; q: number }[]) {
  return (
    <div className="pub-charts">
      <Card>
        <CardHeader title={t('Score by day')} />
        <AreaChart height={130} yMax={100} format={(v) => n(v)} ariaLabel={t('Score by day')} emptyText={t('No history yet')} points={h.map((x) => ({ label: x.day.slice(5), value: x.score }))} />
      </Card>
      <Card>
        <CardHeader title={t('Quality (Q) by day')} lead={t('Pay is multiplied by Q.')} />
        <AreaChart height={130} yMax={100} format={(v) => n(v) + '%'} ariaLabel={t('Quality (Q) by day')} emptyText={t('No history yet')} points={h.map((x) => ({ label: x.day.slice(5), value: Math.round(x.q * 100) }))} color="var(--c2)" />
      </Card>
    </div>
  )
}

function Joins({ rows, showUser }: { rows: JoinSample[]; showUser: boolean }) {
  const { t } = useT()
  const cols: Column<JoinSample>[] = [
    showUser
      ? { key: 'user', header: t('User'), primary: true, cell: (j) => <Link to={'/admin/ads/verify?user=' + j.user}><bdi dir="ltr">{j.user}</bdi></Link> }
      : { key: 'src', header: t('Source'), primary: true, cell: (j) => <Link to={'/admin/ads/verify?source=' + encodeURIComponent(j.source)}><bdi dir="ltr">{j.source}</bdi></Link> },
    { key: 'delay', header: t('Reacted after'), status: true, cell: (j) => <span className={isInstant(j) ? 'pub-flag' : undefined}>{delayText(t, j.delay_s)}{isInstant(j) ? ' · ' + t('instant') : ''}</span> },
    { key: 'at', header: t('Joined'), cell: (j) => <DateText iso={j.clicked_at} style="datetime" /> },
    { key: 'camp', header: t('Campaign'), cell: (j) => (j.campaign ? <Link to={'/admin/ads/audit?by=campaign&id=' + j.campaign}>{n(j.campaign)}</Link> : '—') },
    { key: 'st', header: t('Status'), cell: (j) => (j.void_reason ? <StatusChip tone="danger">{j.void_reason}</StatusChip> : j.left ? <StatusChip tone="warn">{t('Left')}</StatusChip> : <StatusChip tone="ok">{t('Stayed')}</StatusChip>) },
  ]
  return (
    <Card flush>
      <div className="pub-card-pad"><CardHeader title={t('Recent joins')} /></div>
      <div className="admin-list">
        <DataTable caption={t('Recent joins')} rows={rows} rowKey={(j) => `${j.user}-${j.clicked_at}-${j.campaign}`} columns={cols} empty={<EmptyState title={t('No joins yet')} />} />
      </div>
    </Card>
  )
}

function Head({ score, label, extra, banned, actions }: { score: number; label: SourceVerification['label']; extra?: string; banned?: boolean; actions?: React.ReactNode }) {
  const { t } = useT()
  return (
    <Card>
      <div className="pub-score">
        <span className="pub-score-n num">{n(score)}</span>
        <span className="pub-score-side">
          <span className="pub-chips"><LabelChip label={label} />{banned && <StatusChip tone="danger" icon={BanIcon}>{t('Banned')}</StatusChip>}</span>
          {extra && <span className="muted small">{extra}</span>}
        </span>
        <span className="pub-score-act">{actions}</span>
      </div>
    </Card>
  )
}

function SourceView({ source }: { source: string }) {
  const { t } = useT()
  const v = useLive(() => adsCall(adminPublishers.verifySource(source)), [source])
  if (v.loading) return <Skeleton.Page />
  if (v.error || !v.data) return <ErrorState error={v.error ?? ''} onRetry={v.reload} />
  return <SourceBody v={v.data} reload={v.reload} t={t} />
}

function SourceBody({ v, reload, t }: { v: SourceVerification; reload: () => void; t: ReturnType<typeof useT>['t'] }) {
  const toast = useToast()
  const fail = useFail()
  const [ban, setBan] = useState(false)
  // only a channel or a group can be banned; a bot's key cannot
  const m = /^(chan|grp):(-?\d+)$/.exec(v.source)
  const chat = m ? Number(m[2]) : 0
  async function unban() {
    try {
      await adsCall(adminPublishers.unban('chat', chat))
      toast('ok', t('Ban lifted'))
      reload()
    } catch (e) {
      fail(e)
    }
  }
  const actions = chat ? (
    <>
      <LinkButton to={'/admin/ads/audit?by=chat&id=' + chat} variant="secondary" size="sm">{t('Audit details')}</LinkButton>
      {v.banned ? <Button size="sm" variant="secondary" icon={ShieldOff} onClick={() => void unban()}>{t('Lift ban')}</Button> : <Button size="sm" variant="danger" icon={BanIcon} onClick={() => setBan(true)}>{t('Ban')}</Button>}
    </>
  ) : undefined
  return (
    <>
      <Head score={v.score} label={v.label} banned={v.banned} extra={`${v.source} · ${t('Q {q}', { q: n(v.q, { style: 'percent', maximumFractionDigits: 0 }) })}`} actions={actions} />
      <Card>
        <CardHeader title={t('Why this score')} />
        <Reasons items={v.reasons} />
      </Card>
      {history(t, v.history)}
      <Joins rows={v.recent} showUser />
      {ban && <BanDialog target="chat" id={chat} name={v.source} onClose={() => setBan(false)} onDone={() => { setBan(false); reload() }} />}
    </>
  )
}

function UserView({ id }: { id: number }) {
  const { t } = useT()
  const v = useLive(() => (id ? adsCall(adminPublishers.verifyUser(id)) : Promise.reject(new Error('Enter a Telegram user id'))), [id])
  if (v.loading) return <Skeleton.Page />
  if (v.error || !v.data) return <ErrorState error={v.error ?? ''} onRetry={v.reload} />
  return <UserBody v={v.data} reload={v.reload} t={t} />
}

function UserBody({ v, reload, t }: { v: UserVerification; reload: () => void; t: ReturnType<typeof useT>['t'] }) {
  const toast = useToast()
  const fail = useFail()
  const [ban, setBan] = useState(false)
  async function unban() {
    try {
      await adsCall(adminPublishers.unban('user', v.user))
      toast('ok', t('Ban lifted'))
      reload()
    } catch (e) {
      fail(e)
    }
  }
  return (
    <>
      <Head
        score={v.score}
        label={v.label}
        banned={v.banned}
        extra={`${v.user} · ${t('{n} joins', { n: n(v.joins) })} · ${t('{n} voided', { n: n(v.voided) })}`}
        actions={
          <>
            <LinkButton to={'/admin/ads/audit?by=user&id=' + v.user} variant="secondary" size="sm">{t('Audit details')}</LinkButton>
            {v.banned ? <Button size="sm" variant="secondary" icon={ShieldOff} onClick={() => void unban()}>{t('Lift ban')}</Button> : <Button size="sm" variant="danger" icon={BanIcon} onClick={() => setBan(true)}>{t('Ban')}</Button>}
          </>
        }
      />
      <Card>
        <CardHeader title={t('Why this score')} />
        <Reasons items={v.reasons} />
      </Card>
      <Joins rows={v.recent} showUser={false} />
      {ban && <BanDialog target="user" id={v.user} name={String(v.user)} onClose={() => setBan(false)} onDone={() => { setBan(false); reload() }} />}
    </>
  )
}

function ActiveBans() {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const bans = usePaged((cursor) => adsCall(adminPublishers.bans({ active: true, cursor, limit: 50 })), [])
  async function lift(b: Ban) {
    try {
      await adsCall(adminPublishers.unban(b.target, b.id))
      toast('ok', t('Ban lifted'))
      bans.reload()
    } catch (e) {
      fail(e)
    }
  }
  return (
    <Card>
      <CardHeader title={t('Active bans')} />
      {bans.error ? <ErrorState error={bans.error} onRetry={bans.reload} /> : bans.items.length === 0 ? <p className="muted">{bans.loading ? '…' : t('Nobody is banned.')}</p> : (
        <ul className="pub-bans">
          {bans.items.map((b) => (
            <li key={b.target + b.id}>
              <span className="pub-ban-who">
                <StatusChip tone="danger">{b.target === 'chat' ? t('Chat') : t('User')}</StatusChip>
                <Link to={b.target === 'chat' ? `/admin/ads/publishers?chat=${b.id}` : '/admin/ads/verify?user=' + b.id}><bdi dir="ltr">{b.id}</bdi></Link>
              </span>
              <span className="muted small pub-ban-why">{b.reason || '—'} · <DateText iso={b.at} /></span>
              <Button size="sm" variant="secondary" onClick={() => void lift(b)}>{t('Lift ban')}</Button>
            </li>
          ))}
        </ul>
      )}
      {bans.more && <Button variant="secondary" size="sm" loading={bans.loading} onClick={bans.loadMore}>{t('Show more')}</Button>}
    </Card>
  )
}
