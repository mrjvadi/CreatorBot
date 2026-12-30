import { useId, useState, type ReactNode } from 'react'
import { Activity, Bot, Clock3, Megaphone, Plus, Terminal, Wallet, type LucideIcon } from 'lucide-react'
import { api, type Purchase } from '../api'
import { useT } from '../i18n'
import { Link, n, useLoad, useMedia } from '../lib'
import { DateText, LinkButton, MoneyText, PageHeader, Skeleton } from '../ui'
import { BotCard } from './Bots'
import { StateChip } from './Purchases'
import { termOf } from './customer'
import '../styles/pages/telecloud-overview.css'

export function DashboardPage() {
  const { t } = useT()
  const phone = useMedia('(max-width: 760px)')
  const [bots] = useLoad(api.instances, [])
  const [wallet] = useLoad(api.wallet, [])
  const [purchases] = useLoad(api.purchases, [])
  const items = bots.state === 'ok' ? bots.data.items : []
  const balance = wallet.state === 'ok' ? wallet.data.balance.spendable : null
  const unavailable = t('Unavailable')
  const botCount = (value: number) => bots.state === 'ok' ? n(value) : bots.state === 'error' ? unavailable : '…'
  const monitoring = (
    <div key="monitoring" className="tc-monitoring">
        <section className="tc-panel" aria-labelledby="cloud-orders">
          <h2 id="cloud-orders">{t('Purchase activity')}</h2>
          {purchases.state === 'ok' ? <PurchaseChart items={purchases.data.items} /> :
            purchases.state === 'loading' ? <Skeleton.List rows={3} /> : <p className="muted">{unavailable}</p>}
        </section>
        <section className="tc-panel" aria-labelledby="cloud-recent">
          <div className="cloud-section-head"><h2 className="tc-feed-title" id="cloud-recent"><Terminal size={18} aria-hidden />{t('Recent orders')}</h2><Link className="tc-feed-link" to="/purchases">{t('Purchases')}</Link></div>
          {purchases.state === 'ok' && purchases.data.items.length > 0 ? <ul className="tc-feed">
            {[...purchases.data.items].sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at)).slice(0, 3).map((purchase) => (
              <li key={purchase.id}><div><StateChip p={purchase} /><small><DateText iso={purchase.created_at} /></small></div><strong>{purchase.title || purchase.product_title || purchase.product}</strong></li>
            ))}
          </ul> : purchases.state === 'loading' ? <Skeleton.List rows={3} /> : <p className="muted">{purchases.state === 'error' ? unavailable : t('No orders yet')}</p>}
        </section>
      </div>
  )
  const botPreview = (
    <section key="bots" className="tc-panel tc-bot-preview" aria-labelledby="cloud-recent-bots">
        <div className="cloud-section-head"><h2 id="cloud-recent-bots">{t('My bots')}</h2><Link to="/bots">{t('Manage bots')}</Link></div>
        {items.length > 0 ? <div className="bots-grid">{items.slice(0, 3).map((bot) => <BotCard key={bot.id} b={bot} />)}</div> :
          bots.state === 'loading' ? <Skeleton.Tiles count={3} /> : bots.state === 'error' ? <p className="muted">{unavailable}</p> :
          <LinkButton to="/new" icon={Plus}>{t('Create your first bot')}</LinkButton>}
      </section>
  )
  return (
    <div className="tc-overview">
      <PageHeader title={t('Workspace overview')} action={<div className="cloud-page-actions">
        <LinkButton to="/new" icon={Plus}>{t('New bot')}</LinkButton>
        <LinkButton to="/advertise" variant="secondary" icon={Megaphone}>{t('Advertise')}</LinkButton>
      </div>} />
      <section className="tc-kpis" aria-label={t('Status')}>
        <OverviewMetric icon={Bot} tone="sky" label={t('My bots')} value={botCount(items.length)} to="/bots" />
        <OverviewMetric icon={Activity} tone="indigo" label={t('Healthy')} value={botCount(items.filter((item) => item.health === 'healthy').length)} to="/bots?filter=ok" />
        <OverviewMetric icon={Clock3} tone="violet" label={t('Ending soon')} value={botCount(items.filter((item) => termOf(item).phase === 'soon').length)} to="/bots?filter=ending" />
        <OverviewMetric icon={Wallet} tone="emerald" label={t('Wallet balance')} to="/wallet" value={balance ? <MoneyText minor={balance.minor} asset={balance.asset} /> : wallet.state === 'error' ? unavailable : '…'} />
      </section>
      {phone ? [botPreview, monitoring] : [monitoring, botPreview]}
    </div>
  )
}

function OverviewMetric({ icon: Icon, tone, label, value, to }: {
  icon: LucideIcon; tone: string; label: string; value: ReactNode; to: string
}) {
  return <Link to={to} className={'tc-metric tc-' + tone}>
    <span className="tc-metric-icon"><Icon size={21} aria-hidden /></span>
    <span className="tc-metric-label">{label}</span>
    <strong>{value}</strong>
  </Link>
}

function PurchaseChart({ items }: { items: Purchase[] }) {
  const { t, lang } = useT()
  const fill = useId()
  const [range, setRange] = useState<7 | 30>(7)
  const date = new Intl.DateTimeFormat(lang === 'fa' ? 'fa-IR' : 'en-US', { month: 'short', day: 'numeric' })
  const dayKey = (day: Date) => new Date(day.getFullYear(), day.getMonth(), day.getDate()).getTime()
  const counts = new Map<number, number>()
  for (const purchase of items) {
    const key = dayKey(new Date(purchase.created_at))
    counts.set(key, (counts.get(key) ?? 0) + 1)
  }
  const today = new Date()
  const days = Array.from({ length: range }, (_, index) => {
    const day = new Date(today.getFullYear(), today.getMonth(), today.getDate() - range + index + 1)
    return { day, count: counts.get(dayKey(day)) ?? 0 }
  })
  const max = Math.max(1, ...days.map((day) => day.count))
  const total = days.reduce((sum, day) => sum + day.count, 0)
  const chartMax = Math.max(4, Math.ceil(max / 4) * 4)
  const rtl = lang === 'fa'
  const points = days.map(({ count }, index) => [
    rtl ? 566 - 544 * index / (days.length - 1) : 34 + 544 * index / (days.length - 1),
    160 - 132 * count / chartMax,
  ] as const)
  const ticks = [...new Set([0, Math.round((range - 1) / 3), Math.round((range - 1) * 2 / 3), range - 1])]
  const line = points.map(([x, y]) => x + ',' + y).join(' ')
  const area = points[0]![0] + ',160 ' + line + ' ' + points.at(-1)![0] + ',160'
  return <>
    <div className="cloud-section-head">
      <p className="muted small">{t('{n} recent orders in range', { n: n(total) })}</p>
      <div className="cloud-range" role="group" aria-label={t('Date range')}>
        {([7, 30] as const).map((value) => <button key={value} type="button" aria-pressed={range === value} onClick={() => setRange(value)}>{t('{n} days', { n: n(value) })}</button>)}
      </div>
    </div>
    {total === 0 ? <p className="cloud-chart-empty muted">{t('No orders in this range')}</p> : (
      <figure className="tc-chart">
        <svg viewBox="0 0 600 191" role="img" aria-label={t('Purchase activity')}>
          <defs><linearGradient id={fill} x2="0" y2="1"><stop stopColor="currentColor" stopOpacity=".33" /><stop offset="1" stopColor="currentColor" stopOpacity="0" /></linearGradient></defs>
          {[0, 1, 2, 3, 4].map((step) => {
            const y = 160 - 33 * step
            return <g key={step} aria-hidden="true">
              <line className="tc-chart-grid" x1={rtl ? 22 : 34} x2={rtl ? 566 : 578} y1={y} y2={y} />
              <text className="tc-chart-label" x={rtl ? 582 : 16} y={y + 3} textAnchor="middle">{n(step * chartMax / 4)}</text>
            </g>
          })}
          {ticks.map((index) => <text key={index} aria-hidden="true" className="tc-chart-label" x={points[index]![0]} y="181" textAnchor="middle">{date.format(days[index]!.day)}</text>)}
          <polygon points={area} fill={`url(#${fill})`} />
          <polyline points={line} fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinejoin="round" />
          {points.map(([x, y], i) => <circle key={x} cx={x} cy={y} r={days[i]!.count > 0 ? 3.5 : 0} fill="currentColor">
            <title>{date.format(days[i]!.day)} · {n(days[i]!.count)}</title>
          </circle>)}
        </svg>
        <ol className="sr">{days.map(({ day, count }) => <li key={day.getTime()}>{date.format(day)} · {n(count)}</li>)}</ol>
      </figure>
    )}
  </>
}
