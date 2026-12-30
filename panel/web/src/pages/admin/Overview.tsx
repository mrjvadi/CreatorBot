import { DashboardGrid } from '../../components/ui/DashboardGrid'
import { useMemo } from 'react'
import { Activity, AlertTriangle, Banknote, Bot as BotIcon, CheckCircle2, ChevronLeft, CreditCard, Receipt, RefreshCw, ServerCog, ShieldAlert, Users } from 'lucide-react'
import { adminReports, adminWithdrawals, api, type Purchase, type Reports, type Stats } from '../../api'
import { useT } from '../../i18n'
import { useMe } from '../../App'
import { Link, money, n } from '../../lib'
import { Bars, Donut, Progress } from '../../chart'
import { useAdminInstances, useAdminPurchases, useAdminServers, useAdminStats } from '../../data'
import { Card, CardHeader, DateText, EmptyState, ErrorState, IconButton, MoneyText, PageHeader, Skeleton, Stat } from '../../ui'
import { StateChip } from '../Purchases'
import { adsCall, useLive } from './shared'

// «نمای کلی»: hero with the state of the platform, the work queue, trends,
// capacity and the newest purchases. Everything here is read from the lists
// the operator pages already use; trends come from the latest purchases until
// the reports endpoint is wired (see TrendCard).

const DAY = 86_400_000

// Last 7 days against the 7 before, from /api/admin/reports. No chip when the report is missing or the earlier week had nothing to compare with.
function weekDelta(r: Reports | null | undefined): { value: string; dir: 'up' | 'down' | 'flat' } | undefined {
  if (!r || r.daily.length < 14) return undefined
  const sum = (rows: Reports['daily']) => rows.reduce((a, x) => a + x.purchases + x.renewals, 0)
  const cur = sum(r.daily.slice(-7)), prev = sum(r.daily.slice(-14, -7))
  if (prev === 0) return undefined
  if (cur === prev) return { value: n(0) + '٪', dir: 'flat' }
  return { value: n(Math.round((100 * Math.abs(cur - prev)) / prev)) + '٪', dir: cur > prev ? 'up' : 'down' }
}

export function AdminOverviewPage() {
  const { t } = useT()
  const me = useMe()
  const [stats, reloadStats] = useAdminStats({ poll: 30_000 })
  const [servers, reloadServers] = useAdminServers({ poll: 60_000 })
  const [purchases, reloadPurchases] = useAdminPurchases({ poll: 60_000 })
  const [instances] = useAdminInstances({ maxAge: 30_000 })
  const ads = useLive(() => (me.ads ? adsCall(api.adminAds.stats()) : Promise.resolve(null)), [], 60_000)
  // the reports endpoint gives the real per-day series; a failure (503 before deploy) just keeps the fallback
  const rep = useLive(() => adminReports.get(30).catch(() => null), [], 300_000)
  const wd = useLive(() => adminWithdrawals.totals(), [], 30_000)
  const loading = stats.state === 'loading'
  const refresh = () => { reloadStats(); reloadServers(); reloadPurchases(); ads.reload(); wd.reload() }

  const head = (
    <PageHeader title={t('Platform overview')} lead={t('Monitor bot health, purchases and operator queues.')} action={
      <div className="ov-header-actions">
        <IconButton icon={RefreshCw} label={t('Refresh')} variant="secondary" onClick={refresh} className={ads.refreshing || wd.refreshing ? 'spin' : undefined} />
        <Link className="btn btn-primary" to="/admin/instances"><BotIcon aria-hidden />{t('Manage bots')}</Link>
      </div>
    } />
  )
  if (loading) return <div className="dash">{head}<Skeleton.Tiles count={4} /><Skeleton.List rows={4} /></div>
  if (stats.state === 'error') return <div className="dash">{head}<ErrorState error={stats.error} onRetry={reloadStats} /></div>
  if (stats.state !== 'ok') return null
  const d: Stats = stats.data
  const held = ads.data?.held ?? 0
  const wdOpen = wd.data?.pending_count ?? 0
  const other = Math.max(0, d.instances - d.running - d.unhealthy)
  // honest delta: the 7 days against the 7 days before them, from the reports' own daily rows
  const salesDelta = weekDelta(rep.data)

  type Row = { key: string; to: string; icon: typeof CreditCard; n: number; label: string; tone: 'warn' | 'danger' }
  const queue: Row[] = []
  if (d.pending_topups > 0) queue.push({ key: 'topups', to: '/admin/topups?status=pending', icon: CreditCard, n: d.pending_topups, label: t('Pending top-ups'), tone: 'warn' })
  if (wdOpen > 0) {
    const claimed = wd.data?.processing_count ?? 0
    queue.push({ key: 'wd', to: '/admin/withdrawals' + (claimed > 0 && claimed === wdOpen ? '?status=processing' : ''), icon: Banknote, n: wdOpen, label: claimed > 0 ? t('Pending payouts') + ' (' + t('{n} being paid', { n: n(claimed) }) + ')' : t('Pending payouts'), tone: 'warn' })
  }
  if (d.unhealthy > 0) queue.push({ key: 'unhealthy', to: '/admin/instances?status=unhealthy', icon: Activity, n: d.unhealthy, label: t('Unhealthy bots'), tone: 'danger' })
  if (held > 0) queue.push({ key: 'held', to: '/admin/ads/settlements?state=held', icon: ShieldAlert, n: held, label: t('Payouts on hold'), tone: 'warn' })
  if (d.servers_draining > 0) queue.push({ key: 'drain', to: '/admin/servers', icon: ServerCog, n: d.servers_draining, label: t('Servers draining'), tone: 'warn' })
  const allOk = queue.length === 0
  const queuesFailed = !!(wd.error || ads.error)

  return (
    <div className="dash">
      {head}

      <DashboardGrid className="operator-grid">
        <section className="tiles dash-kpis" aria-label={t('Work queue')}>
          <Stat icon={CreditCard} tone={d.pending_topups > 0 ? 'amber' : 'teal'} label={t('Pending top-ups')} to="/admin/topups?status=pending" value={n(d.pending_topups)} />
          <Stat icon={Banknote} tone={wdOpen > 0 ? 'amber' : 'teal'} label={t('Pending payouts')} to="/admin/withdrawals" value={wd.error ? t('Unavailable') : n(wdOpen)} />
          <Stat icon={Activity} tone={d.unhealthy > 0 ? 'danger' : 'teal'} label={t('Unhealthy bots')} to="/admin/instances?status=unhealthy" value={n(d.unhealthy)} />
          <Stat icon={Receipt} tone="violet" label={t('Purchases in 7 days')} to="/admin/purchases" value={n(d.purchases_7d)} delta={salesDelta} note={salesDelta ? t('Than the 7 days before') + ' · ' + t('{n} today', { n: n(d.purchases_today) }) : t('{n} today', { n: n(d.purchases_today) })} />
        </section>
        <TrendCard report={rep.data} state={purchases.state} items={purchases.state === 'ok' ? purchases.data.items : []} />
        <Card as="section" className="dash-health">
          <CardHeader title={t('Bots by health')} action={<Link to="/admin/instances" className="card-link">{t('Manage bots')}<ChevronLeft size={14} className="flip-ltr" aria-hidden /></Link>} />
          <Donut ariaLabel={t('Bots by health')} emptyText={t('No bots yet')} centerValue={n(d.instances)} centerLabel={t('Bots')} format={(v) => n(v)} percent={(v) => n(Math.round(v)) + '٪'} slices={[
            { label: t('Healthy'), value: d.running, color: 'var(--c2)' },
            { label: t('Unhealthy'), value: d.unhealthy, color: 'var(--c5)' },
            { label: t('Starting or stopped'), value: other, color: 'var(--c6)' },
          ]} />
        </Card>
        <section className="hero dash-hero" aria-labelledby="ovx-h">
          <div className="ovx-hero-top">
            <div className="ovx-hero-title" id="ovx-h"><Activity size={18} aria-hidden />{t('Platform state')}</div>
            <span className="ovx-state">{allOk && !queuesFailed ? <><CheckCircle2 size={14} aria-hidden />{t('Everything is in order')}</> : <><AlertTriangle size={14} aria-hidden />{t('{n} items need action', { n: n(queue.length) })}</>}</span>
          </div>
          <div className="hero-bal">{t('{n} of {total} bots running', { n: n(d.running), total: n(d.instances) })}</div>
          <div className="hero-bar"><Progress value={d.running} max={Math.max(1, d.instances)} tone="hot" ariaLabel={t('Bots running')} /></div>
          <div className="ovx-hero-grid">
            <div><b>{n(d.users)}</b><span>{t('Customers')}</span></div>
            <div><b>{n(d.purchases_today)}</b><span>{t('Purchases today')}</span></div>
            <div><b>{n(d.servers)}</b><span>{t('Servers')}</span></div>
          </div>
        </section>
        <Card as="section" className="dash-work">
          <CardHeader title={t('Needs action')} />
          {allOk && !queuesFailed ? (
            <div className="cb-al-ok" role="status"><span className="cb-al-ico t-ok"><CheckCircle2 aria-hidden /></span>{t('No items waiting in these queues')}</div>
          ) : (
            <ul className="ovx-work">
              {queue.map((a) => (
                <li key={a.key}>
                  <Link to={a.to}>
                    <span className={'cb-al-ico t-' + a.tone}>{a.tone === 'danger' ? <AlertTriangle aria-hidden /> : <a.icon aria-hidden />}</span>
                    <span>{a.label}</span>
                    <span className="ovx-n">{n(a.n)}</span>
                    <ChevronLeft size={16} className="flip-ltr muted" aria-hidden />
                  </Link>
                </li>
              ))}
            </ul>
          )}
          {queuesFailed && <p className="ovx-note" role="status">{t('Some queues could not be loaded')}</p>}
        </Card>
        <Card as="section" className="dash-capacity">
          <CardHeader title={t('Server capacity')} lead={t('{used} of {cap} slots used', { used: n(d.used), cap: n(d.capacity) })} action={<Link to="/admin/servers" className="card-link">{t('Servers')}<ChevronLeft size={14} className="flip-ltr" aria-hidden /></Link>} />
          <div className="ovx-srv">
            <Progress value={d.used} max={Math.max(1, d.capacity)} auto ariaLabel={t('Server capacity')} valueText={n(Math.round((100 * d.used) / Math.max(1, d.capacity))) + '٪'} label={t('All servers')} />
            {servers.state === 'ok' && servers.data.slice(0, 5).map((s) => {
              const off = Date.now() - new Date(s.last_seen).getTime() > 90_000
              return (
                <div key={s.id} className="ovx-srv-row">
                  <Progress size="sm" value={s.used} max={Math.max(1, s.capacity)} auto ariaLabel={s.id} label={<span className="ltr-iso">{s.id}{s.region ? ' · ' + s.region : ''}{off ? ' · ' + t('Offline') : s.draining ? ' · ' + t('Draining') : ''}</span>} valueText={n(s.used) + '/' + n(s.capacity)} />
                </div>
              )
            })}
            {servers.state === 'loading' && <Skeleton.List rows={3} />}
          </div>
        </Card>
        <ByProduct state={instances.state} data={instances.state === 'ok' ? instances.data : null} />
        <RecentPurchases state={purchases.state} items={purchases.state === 'ok' ? purchases.data.items : []} />
        <div className="stack">
          <Card as="section">
            <CardHeader title={t('Operator shortcuts')} />
            <div className="dash-q">
              {[
                { to: '/admin/users', icon: Users, label: t('Customers'), text: t('Credit balances and open support panels'), tone: 'blue' },
                { to: '/admin/instances', icon: BotIcon, label: t('Manage bots'), text: t('Check health and manage versions'), tone: 'teal' },
                { to: '/admin/topups?status=pending', icon: CreditCard, label: t('Top-ups'), text: t('Review wallet funding requests'), tone: 'amber' },
                { to: '/admin/withdrawals', icon: Banknote, label: t('Withdrawals'), text: t('Review and process payouts'), tone: 'violet' },
              ].map((x) => (
                <Link key={x.to} to={x.to} className={'dash-q-i q-' + x.tone}>
                  <span className="dash-q-ico"><x.icon aria-hidden /></span>
                  <strong>{x.label}</strong>
                  <span className="muted small">{x.text}</span>
                </Link>
              ))}
            </div>
          </Card>
          {me.ads && (
            <Card as="section">
              <CardHeader title={t('Ads management')} action={<Link to="/admin/ads" className="card-link">{t('Open')}<ChevronLeft size={14} className="flip-ltr" aria-hidden /></Link>} />
              {ads.data ? (
                <div className="stack-sm">
                  <div className="between row"><span className="muted small">{t('Paid to bot owners')}</span><MoneyText minor={ads.data.paid_total.minor} asset={ads.data.paid_total.asset} /></div>
                  <div className="between row"><span className="muted small">{t('Waiting to be paid')}</span><span className="num">{money(ads.data.pending_payout.minor, ads.data.pending_payout.asset)}</span></div>
                </div>
              ) : ads.error ? <p className="muted small">{t('The ads service is not available')}</p> : <Skeleton.List rows={2} />}
            </Card>
          )}
        </div>
      </DashboardGrid>
    </div>
  )
}

// ── trend: bars per day from the latest purchases ──────────────────────────
// Until GET /api/admin/reports is wired this is built from the newest 100
// purchases and says so. Swap `days`/`series` for the report when it exists.
function TrendCard({ state, items, report }: { state: string; items: Purchase[]; report: Reports | null }) {
  const { t, lang } = useT()
  const fmt = new Intl.DateTimeFormat(lang === 'fa' ? 'fa-IR-u-nu-latn' : 'en-US', { month: 'short', day: 'numeric' })
  const series = useMemo(() => {
    const key = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
    const by = new Map<number, number>()
    for (const p of items) by.set(key(new Date(p.created_at)), (by.get(key(new Date(p.created_at))) ?? 0) + 1)
    const today = new Date()
    return Array.from({ length: 14 }, (_, i) => {
      const dd = new Date(today.getFullYear(), today.getMonth(), today.getDate() - 13 + i)
      return { label: fmt.format(dd), value: by.get(key(dd)) ?? 0 }
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [items, lang])
  const oldest = items.length ? Math.min(...items.map((p) => Date.parse(p.created_at))) : Date.now()
  const partial = items.length >= 100 && Date.now() - oldest < 14 * DAY
  if (report && report.daily.length >= 14) {
    const last = report.daily.slice(-14)
    const items14 = last.map((d) => ({ label: fmt.format(new Date(Number(d.day.slice(0, 4)), Number(d.day.slice(5, 7)) - 1, Number(d.day.slice(8, 10)), 12)), value: d.purchases + d.renewals }))
    return (
      <Card as="section" className="dash-trend">
        <CardHeader title={t('Purchases per day')} lead={t('Last 14 days, purchases and renewals')} action={<Link to="/admin/reports" className="card-link">{t('Reports')}<ChevronLeft size={14} className="flip-ltr" aria-hidden /></Link>} />
        <Bars items={items14} height={220} format={(v) => n(v)} ariaLabel={t('Purchases per day over the last 14 days')} emptyText={t('No purchases in this period')} />
      </Card>
    )
  }
  return (
    <Card as="section" className="dash-trend">
      <CardHeader title={t('Purchases per day')} lead={partial ? t('From the latest {n} purchases only', { n: n(items.length) }) : t('Last 14 days, from the latest {n} purchases', { n: n(items.length) })} />
      {state === 'loading' ? <Skeleton.List rows={3} /> : <Bars items={series} height={220} format={(v) => n(v)} ariaLabel={t('Purchases per day over the last 14 days')} emptyText={t('No purchases in this period')} />}
    </Card>
  )
}

function ByProduct({ state, data }: { state: string; data: { items: { product: string; product_title: string }[]; total: number } | null }) {
  const { t } = useT()
  const slices = useMemo(() => {
    const m = new Map<string, number>()
    for (const i of data?.items ?? []) m.set(i.product_title || i.product, (m.get(i.product_title || i.product) ?? 0) + 1)
    return [...m.entries()].map(([label, value]) => ({ label, value }))
  }, [data])
  const partial = !!data && data.total > data.items.length
  return (
    <Card as="section">
      <CardHeader title={t('Bots by product')} lead={partial ? t('From the first {n} bots', { n: n(data!.items.length) }) : undefined} />
      {state === 'loading' ? <Skeleton.List rows={3} /> : <Donut slices={slices} format={(v) => n(v)} percent={(v) => n(Math.round(v)) + '٪'} ariaLabel={t('Bots by product')} emptyText={t('No bots yet')} centerValue={n(data?.items.length ?? 0)} centerLabel={t('Bots')} />}
    </Card>
  )
}

function RecentPurchases({ state, items }: { state: string; items: Purchase[] }) {
  const { t } = useT()
  const rows = items.slice(0, 8)
  return (
    <section className="card pad-0 dash-orders" aria-labelledby="ovx-rp">
      <div className="dash-orders-head"><h2 id="ovx-rp">{t('Recent purchases')}</h2><Link to="/admin/purchases" className="card-link">{t('Users’ purchases')}<ChevronLeft size={14} className="flip-ltr" aria-hidden /></Link></div>
      <div>
        {state === 'loading' && <div className="dt-empty"><Skeleton.List rows={3} /></div>}
        {state === 'ok' && rows.length === 0 && <EmptyState icon={Receipt} title={t('No purchases yet')} />}
        {rows.length > 0 && (
          <>
            <table className="dash-orders-table">
              <thead><tr><th scope="col">{t('Product')}</th><th scope="col">{t('User')}</th><th scope="col">{t('Date')}</th><th scope="col" className="num">{t('Amount')}</th><th scope="col">{t('Status')}</th></tr></thead>
              <tbody>{rows.map((p) => (
                <tr key={p.id}>
                  <td><strong>{p.title || p.product_title || p.product}</strong></td>
                  <td className="num"><Link to={'/admin/users/' + p.user}>{p.user}</Link></td>
                  <td><DateText iso={p.created_at} /></td>
                  <td className="num">{p.free ? t('Free') : p.price?.asset ? <MoneyText minor={p.price.minor} asset={p.price.asset} /> : '—'}</td>
                  <td><StateChip p={p} /></td>
                </tr>))}
              </tbody>
            </table>
            <ul className="dt-cards dash-orders-cards">{rows.map((p) => (
              <li key={p.id} className="dt-card"><div className="dt-card-main">
                <div className="dt-line1"><span className="dt-primary">{p.title || p.product_title || p.product}</span><StateChip p={p} /></div>
                <div className="dt-meta"><span><DateText iso={p.created_at} /></span><span>{p.free ? t('Free') : p.price?.asset ? <MoneyText minor={p.price.minor} asset={p.price.asset} /> : '—'}</span></div>
              </div></li>))}
            </ul>
          </>
        )}
      </div>
    </section>
  )
}
