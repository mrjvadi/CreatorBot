import { useMemo, useState } from 'react'
import { BarChart3, Bot as BotIcon, Download, Receipt, TrendingUp, UserPlus, Users, Wallet } from 'lucide-react'
import { adminReports, ApiError, type ReportCounts, type Reports } from '../../api'
import { AreaChart, Bars, Donut } from '../../chart'
import { useT } from '../../i18n'
import { money, n } from '../../lib'
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader, Skeleton, Stat, StatusChip } from '../../ui'
import { downloadCsv, tonOf } from './moneyCsv'
import { useHashQuery, useLive } from './shared'
import '../../styles/pages/admin-reports.css'

// «گزارش‌ها»: trends over 7/30/90 days from GET /api/admin/reports. Every
// number is the server's; a delta is only drawn when the previous window had
// a non-zero value to compare with.

type Days = 7 | 30 | 90
const PERIODS: Days[] = [7, 30, 90]

function dayLabel(iso: string, locale: string): string {
  const [y = 2000, m = 1, d = 1] = iso.split('-').map(Number)
  return new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric' }).format(new Date(y, (m || 1) - 1, d || 1, 12))
}

export function AdminReportsPage() {
  const { t, lang } = useT()
  const [q, setQ] = useHashQuery()
  const days: Days = q.get('days') === '30' ? 30 : q.get('days') === '90' ? 90 : 7
  // 404/502/503 mean the reports service is not deployed or not answering yet: a calm state, not an error
  const live = useLive<Reports | 'na'>(() => adminReports.get(days).catch((e: unknown) => { if (e instanceof ApiError && [404, 502, 503].includes(e.status)) return 'na' as const; throw e }), [days])
  const [series, setSeries] = useState<'users' | 'bots'>('users')
  const locale = lang === 'fa' ? 'fa-IR-u-nu-latn' : 'en-US'
  const r = live.data === 'na' ? null : live.data

  const csv = () => {
    if (!r) return
    downloadCsv('creatorbot-report-' + r.from + '_' + r.to,
      ['day', 'purchases', 'renewals', 'paid_purchases', 'revenue_' + r.revenue_asset, 'other_asset_purchases', 'new_users', 'new_bots', 'ended'],
      r.daily.map((d) => [d.day, d.purchases, d.renewals, d.paid_purchases, tonOf(d.revenue_minor), d.other_asset_purchases, d.new_users, d.new_bots, d.ended]))
  }

  const head = (
    <PageHeader title={t('Reports')} lead={r ? t('{from} to {to}', { from: dayLabel(r.from, locale), to: dayLabel(r.to, locale) }) : t('Sales and growth over time.')} action={
      <div className="rp-actions">
        <div className="rp-seg" role="group" aria-label={t('Period')}>
          {PERIODS.map((p) => (
            <button key={p} type="button" aria-pressed={p === days} className={p === days ? 'on' : ''} onClick={() => setQ({ days: p === 7 ? null : String(p) }, true)}>{t('{n} days', { n: n(p) })}</button>
          ))}
        </div>
        <Button variant="secondary" icon={Download} onClick={csv} disabled={!r}>{t('Export CSV')}</Button>
      </div>
    } />
  )

  if ((live.error || live.data === 'na') && !r) {
    const unavailable = live.data === 'na'
    return (
      <div className="rp">
        {head}
        {unavailable
          ? <Card><EmptyState icon={BarChart3} title={t('Reports are not available yet')} action={<Button variant="secondary" onClick={live.reload}>{t('Try again')}</Button>}>{t('The reports service is not answering on this server yet. Nothing is wrong with your data; try again in a few minutes.')}</EmptyState></Card>
          : <ErrorState error={live.error ?? ''} onRetry={live.reload} />}
      </div>
    )
  }
  if (!r) return <div className="rp">{head}<Skeleton.Tiles count={4} /><Skeleton.List rows={4} /></div>

  return <Body r={r} head={head} series={series} setSeries={setSeries} locale={locale} />
}

// true when the last day of the report is today (local or UTC), so its bar is partial
function isToday(iso: string): boolean {
  const d = new Date()
  const loc = d.getFullYear() + '-' + String(d.getMonth() + 1).padStart(2, '0') + '-' + String(d.getDate()).padStart(2, '0')
  return iso === loc || iso === d.toISOString().slice(0, 10)
}

function delta(cur: number, prev: number, t: (k: string, p?: Record<string, string>) => string) {
  const goodWhenUp = true
  if (prev === 0) return { note: t('Previous period: {n}', { n: n(0) }) }
  const pct = Math.round(Math.abs(cur - prev) / prev * 100)
  const up = cur > prev
  if (cur === prev) return { chip: { value: n(0) + '٪', dir: 'flat' as const }, note: t('Previous period: {n}', { n: n(prev) }) }
  // Stat paints "up" green and "down" red; flip the direction when more is worse
  const dir = (up === goodWhenUp ? 'up' : 'down') as 'up' | 'down'
  return { chip: { value: n(pct) + '٪', dir }, note: t('Previous period: {n}', { n: n(prev) }) }
}

function Body({ r, head, series, setSeries, locale }: { r: Reports; head: React.ReactNode; series: 'users' | 'bots'; setSeries: (s: 'users' | 'bots') => void; locale: string }) {
  const { t } = useT()
  const asset = r.revenue_asset || 'TON'
  const tot = r.totals, prev = r.previous
  const sold = (c: ReportCounts) => c.purchases + c.renewals
  const noData = r.daily.every((d) => d.purchases + d.renewals + d.new_users + d.new_bots + d.ended === 0) && tot.revenue_minor === 0

  const dRev = delta(tot.revenue_minor, prev.revenue_minor, t)
  const dSold = delta(sold(tot), sold(prev), t)
  const dUsers = delta(tot.new_users, prev.new_users, t)
  const dBots = delta(tot.new_bots, prev.new_bots, t)

  const labels = useMemo(() => r.daily.map((d) => dayLabel(d.day, locale)), [r, locale])
  const revBars = r.daily.map((d, i) => ({ label: labels[i] ?? '', value: tonOf(d.revenue_minor) }))
  const growth = r.daily.map((d, i) => ({ label: labels[i] ?? '', value: series === 'users' ? d.new_users : d.new_bots }))
  const slices = r.by_product.filter((p) => p.revenue_minor > 0).map((p) => ({ label: p.title || p.product, value: tonOf(p.revenue_minor) }))
  const plans = [...r.by_plan].sort((a, b) => b.revenue_minor - a.revenue_minor || b.purchases - a.purchases).slice(0, 10)
  const ton = (v: number) => n(v, { maximumFractionDigits: 2 }) + ' ' + asset

  return (
    <div className="rp">
      {head}
      <section className="tiles rp-kpis" aria-label={t('Key figures')}>
        <Stat icon={Wallet} tone="blue" label={t('Revenue')} value={money(tot.revenue_minor, asset)} delta={dRev.chip} note={prev.revenue_minor === 0 ? dRev.note : t('Previous period: {n}', { n: money(prev.revenue_minor, asset) })} />
        <Stat icon={Receipt} tone="violet" label={t('Purchases and renewals')} value={n(sold(tot))} delta={dSold.chip} note={dSold.note} />
        <Stat icon={UserPlus} tone="teal" label={t('New users')} value={n(tot.new_users)} delta={dUsers.chip} note={dUsers.note} />
        <Stat icon={BotIcon} tone="amber" label={t('New bots')} value={n(tot.new_bots)} delta={dBots.chip} note={dBots.note} />
        <Stat icon={Users} tone="plain" label={t('Paying customers')} value={n(r.paying_customers)} note={t('{n} bots running now', { n: n(r.active_bots_now) })} />
      </section>

      {noData && <Card><EmptyState icon={BarChart3} title={t('Nothing happened in this period')}>{t('Pick a longer period or come back after the first purchases.')}</EmptyState></Card>}

      {!noData && (
        <>
          <div className="rp-row">
            <Card as="section">
              <CardHeader title={t('Revenue per day')} lead={t('Completed paid purchases only, in {asset}', { asset })} />
              <Bars items={revBars} height={230} format={ton} ariaLabel={t('Revenue per day')} emptyText={t('No revenue in this period')} />
              {isToday(r.to) && <p className="rp-foot">{t('The last day is today and is not finished yet.')}</p>}
              {tot.other_asset_purchases > 0 && <p className="rp-foot">{t('{n} paid purchases in another asset are not in this total.', { n: n(tot.other_asset_purchases) })}</p>}
            </Card>
            <Card as="section">
              <CardHeader title={t('Revenue by product')} />
              <Donut slices={slices} format={ton} percent={(v) => n(Math.round(v)) + '٪'} ariaLabel={t('Revenue by product')} emptyText={t('No revenue in this period')} centerValue={n(tot.revenue_minor / 1e9, { maximumFractionDigits: 1 })} centerLabel={asset} />
            </Card>
          </div>

          <div className="rp-row">
            <Card as="section">
              <CardHeader title={t('Growth')} action={
                <div className="rp-seg" role="group" aria-label={t('Series')}>
                  <button type="button" className={series === 'users' ? 'on' : ''} aria-pressed={series === 'users'} onClick={() => setSeries('users')}>{t('New users')}</button>
                  <button type="button" className={series === 'bots' ? 'on' : ''} aria-pressed={series === 'bots'} onClick={() => setSeries('bots')}>{t('New bots')}</button>
                </div>} />
              <AreaChart points={growth} height={230} format={(v) => n(v)} ariaLabel={series === 'users' ? t('New users per day') : t('New bots per day')} emptyText={t('No data')} />
              <p className="rp-foot rp-ended">
                <TrendingUp size={14} aria-hidden />{t('Bots that ended')}: <b>{n(tot.ended)}</b>
                {prev.ended > 0 || tot.ended > 0 ? <StatusChip tone={tot.ended > prev.ended ? 'danger' : 'ok'}>{t('Previous period: {n}', { n: n(prev.ended) })}</StatusChip> : null}
              </p>
            </Card>
            <Card as="section" flush>
              <div className="rp-tab-head"><CardHeader title={t('Best plans')} lead={t('By revenue in this period')} /></div>
              {plans.length === 0 ? <EmptyState icon={Receipt} title={t('No purchases in this period')} /> : (
                <ul className="rp-plans">
                  {plans.map((p, i) => (
                    <li key={p.kind + p.plan + i}>
                      <span className="rp-rank">{n(i + 1)}</span>
                      <span className="rp-plan-main"><b>{p.title || p.plan}</b><small>{p.product}</small></span>
                      <StatusChip tone={p.kind === 'package' ? 'info' : 'neutral'}>{p.kind === 'package' ? t('Package') : t('Plan')}</StatusChip>
                      <span className="rp-num">{n(p.purchases)}<small>{t('sales')}</small></span>
                      <span className="rp-num rp-rev">{money(p.revenue_minor, asset)}</span>
                    </li>
                  ))}
                </ul>
              )}
            </Card>
          </div>
        </>
      )}
    </div>
  )
}
