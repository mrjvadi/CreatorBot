import { Activity, AlertTriangle, ChevronLeft, Banknote, Bot as BotIcon, CheckCircle2, CreditCard, Megaphone, Receipt, RefreshCw, ServerCog, ShieldAlert, Users } from 'lucide-react'
import { adminWithdrawals, api, type Stats } from '../../api'
import { useT } from '../../i18n'
import { useMe } from '../../App'
import { Link, money, n } from '../../lib'
import { ErrorState, IconButton, MoneyText, PageHeader, Skeleton, Stat } from '../../ui'
import { adsCall, Meter, useLive } from './shared'
import '../../styles/pages/admin.css'

// «نمای کلی»: what needs action first, then the state of the platform.

export function AdminOverviewPage() {
  const { t } = useT()
  const me = useMe()
  const s = useLive(() => api.admin.stats(), [], 30_000)
  const ads = useLive(() => (me.ads ? adsCall(api.adminAds.stats()) : Promise.resolve(null)), [], 30_000)
  const wd = useLive(() => adminWithdrawals.totals(), [], 30_000)
  const stamp = s.updatedAt ? new Date(s.updatedAt).toLocaleTimeString(document.documentElement.lang === 'fa' ? 'fa-IR' : 'en-US', { hour: '2-digit', minute: '2-digit' }) : ''

  const refresh = (
    <div className="ov-stamp">
      {stamp && (
        <span className="muted small" role="status" aria-live="polite">
          {t('Updated {time}', { time: stamp })}
        </span>
      )}
      <IconButton icon={RefreshCw} label={t('Refresh')} variant="secondary" onClick={() => { s.reload(); ads.reload(); wd.reload() }} className={s.refreshing ? 'spin' : undefined} />
    </div>
  )
  const head = (
    <PageHeader title={t('Platform overview')} lead={t('Monitor bot health, purchases and operator queues.')} action={
      <div className="ov-header-actions">
        {refresh}
        <Link className="btn btn-primary" to="/admin/instances"><BotIcon aria-hidden />{t('Manage bots')}</Link>
      </div>
    } />
  )

  if (s.loading)
    return (
      <>
        {head}
        <Skeleton.Tiles count={6} />
      </>
    )
  if (s.error || !s.data)
    return (
      <>
        {head}
        <ErrorState error={s.error} onRetry={s.reload} />
      </>
    )
  const d: Stats = s.data
  const held = ads.data?.held ?? 0
  const actions: { key: string; to: string; icon: typeof CreditCard; n: number; label: string; tone: 'warn' | 'danger' }[] = []
  if (d.pending_topups > 0) actions.push({ key: 'topups', to: '/admin/topups?status=pending', icon: CreditCard, n: d.pending_topups, label: t('Pending top-ups'), tone: 'warn' })
  const wdOpen = wd.data?.pending_count ?? 0
  if (wdOpen > 0) {
    const claimed = wd.data?.processing_count ?? 0
    actions.push({ key: 'withdrawals', to: '/admin/withdrawals' + (claimed > 0 && claimed === wdOpen ? '?status=processing' : ''), icon: Banknote, n: wdOpen, label: claimed > 0 ? t('Pending payouts') + ' (' + t('{n} being paid', { n: n(claimed) }) + ')' : t('Pending payouts'), tone: 'warn' })
  }
  if (d.unhealthy > 0) actions.push({ key: 'unhealthy', to: '/admin/instances?status=unhealthy', icon: Activity, n: d.unhealthy, label: t('Unhealthy bots'), tone: 'danger' })
  if (held > 0) actions.push({ key: 'held', to: '/admin/ads/settlements?state=held', icon: ShieldAlert, n: held, label: t('Payouts on hold'), tone: 'warn' })
  if (d.servers_draining > 0) actions.push({ key: 'drain', to: '/admin/servers', icon: ServerCog, n: d.servers_draining, label: t('Servers draining'), tone: 'warn' })

  const zero = (v: number) => (v === 0 ? ' is-zero' : '')
  return (
    <>
      {head}
      <section aria-labelledby="ov-state" className="ov-metrics stack-sm">
        <h2 id="ov-state" className="h-sec">
          {t('Platform metrics')}
        </h2>
        <div className="ov-tiles">
          <div className={zero(d.running)}>
            <Stat icon={BotIcon} label={t('Bots running')} to="/admin/instances?status=healthy" value={n(d.running)} note={t('of {total} bots', { total: n(d.instances) })} />
          </div>
          <div className={zero(d.users)}>
            <Stat icon={Users} label={t('Customers')} to="/admin/users" value={n(d.users)} />
          </div>
          <div className={zero(d.purchases_today)}>
            <Stat icon={Receipt} label={t('Purchases today')} to="/admin/purchases" value={n(d.purchases_today)} note={t('{n} in 7 days', { n: n(d.purchases_7d) })} />
          </div>
          <div className={zero(d.servers)}>
            <Stat icon={ServerCog} label={t('Servers')} to="/admin/servers" value={n(d.servers)} note={d.servers_draining ? t('{n} draining', { n: n(d.servers_draining) }) : undefined} />
          </div>
        </div>
      </section>

      <section className="cloud-operations" aria-labelledby="cloud-health-title">
        <div className="cloud-health">
          <div className="cloud-health-head">
            <h2 id="cloud-health-title" className="h-sec">{t('Bot health summary')}</h2>
            <Link to="/admin/instances">{t('Manage bots')}</Link>
          </div>
          <div className="cloud-health-meters">
            {[
              { label: t('Bots running'), value: d.running, href: '/admin/instances?status=healthy', tone: 'running' },
              { label: t('Unhealthy bots'), value: d.unhealthy, href: '/admin/instances?status=unhealthy', tone: 'unhealthy' },
            ].map(({ label, value, href, tone }) => (
              <Link key={tone} to={href} className={'cloud-health-item ' + tone}>
                <span>{label}</span>
                <strong>{t('of {total} bots', { total: n(d.instances) })} · {n(value)}</strong>
                <div className="cloud-health-track" aria-hidden="true">
                  <div style={{ inlineSize: `${d.instances > 0 ? Math.min(100, 100 * value / d.instances) : 0}%` }} />
                </div>
              </Link>
            ))}
          </div>
        </div>
      </section>

      <div className="ov-workspace">
        <section className="ov-work-card" aria-labelledby="ov-shortcuts">
          <h2 id="ov-shortcuts" className="h-sec">{t('Operator shortcuts')}</h2>
          <div className="ov-shortcuts">
            {[
              { to: '/admin/users', icon: Users, title: t('Customers'), detail: t('Credit balances and open support panels') },
              { to: '/admin/instances', icon: BotIcon, title: t('Manage bots'), detail: t('Check health and manage versions') },
              { to: '/admin/topups?status=pending', icon: CreditCard, title: t('Top-ups'), detail: t('Review wallet funding requests') },
              { to: '/admin/withdrawals', icon: Banknote, title: t('Withdrawals'), detail: t('Review and process payouts') },
            ].map(({ to, icon: Icon, title, detail }) => (
              <Link className="ov-shortcut" key={to} to={to}>
                <span className="ov-shortcut-icon"><Icon aria-hidden /></span>
                <span><strong>{title}</strong><small>{detail}</small></span>
                <ChevronLeft className="ov-shortcut-arrow" aria-hidden />
              </Link>
            ))}
          </div>
        </section>
        <section aria-labelledby="ov-act" className="ov-work-card stack-sm">
          <h2 id="ov-act" className="h-sec">
            {t('Needs action')}
          </h2>
          {actions.length === 0 && !wd.loading && !ads.loading && !wd.error && !ads.error ? (
            <div className="ov-ok" role="status">
              <CheckCircle2 aria-hidden /> {t('No items waiting in these queues')}
            </div>
          ) : (
            <div className="ov-actions">
              {actions.map((a) => (
                <Link key={a.key} to={a.to} className={'ov-act ov-' + a.tone}>
                  <span className="ov-act-icon">{a.tone === 'danger' ? <AlertTriangle aria-hidden /> : <a.icon aria-hidden />}</span>
                  <span className="ov-act-n num">{n(a.n)}</span>
                  <span className="ov-act-label">{a.label}</span>
                </Link>
              ))}
            </div>
          )}
          {(wd.error || ads.error) && <p className="muted small" role="status">{t('Some queues could not be loaded')}</p>}
        </section>
      </div>

      <section aria-labelledby="ov-infrastructure" className="stack-sm">
        <h2 id="ov-infrastructure" className="h-sec">{t('Infrastructure')}</h2>
        <div className="ov-tiles ov-infrastructure">
          <div className="ov-wide">
            <Stat icon={ServerCog} text label={t('Server capacity')} to="/admin/servers">
              <span>{t('{used} of {cap} slots used', { used: n(d.used), cap: n(d.capacity) })}</span>
            </Stat>
            <div className="ov-meter">
              <Meter value={d.used} max={d.capacity} label={t('Server capacity')} />
            </div>
          </div>
          {me.ads && (
            <div className="ov-wide">
              <Stat icon={Megaphone} label={t('Ads management')} to="/admin/ads">
                {ads.data ? (
                  <span className="ov-ads">
                    <span>
                      {t('Paid to bot owners')}: <MoneyText minor={ads.data.paid_total.minor} asset={ads.data.paid_total.asset} />
                    </span>
                    <span className="muted small">
                      {t('Waiting to be paid')}: {money(ads.data.pending_payout.minor, ads.data.pending_payout.asset)}
                    </span>
                  </span>
                ) : ads.error ? (
                  <span className="muted small">{t('The ads service is not available')}</span>
                ) : (
                  <span className="muted small">…</span>
                )}
              </Stat>
            </div>
          )}
        </div>
      </section>
    </>
  )
}
