import { latinDigits } from '../lib-search'
import { DashboardGrid } from '../components/ui/DashboardGrid'
import { useMemo, useState } from 'react'
import { ArrowUpLeft, Bot as BotIcon, CheckCircle2, ChevronLeft, Clock3, Megaphone, Plus, Receipt, TriangleAlert, Wallet as WalletIcon } from 'lucide-react'
import { useMe } from '../App'
import { api, type Instance, type Purchase } from '../api'
import { AlertCenterList } from '../components/AlertCenter'
import { useBots, usePurchases, useWallet } from '../data'
import { useT } from '../i18n'
import { Link, n, useLoad } from '../lib'
import { Bars, Progress, Spark } from '../chart'
import { Card, CardHeader, DateText, EmptyState, LinkButton, MoneyText, PageHeader, Skeleton, Stat } from '../ui'
import { needsAttention } from './Bots'
import { StateChip } from './Purchases'
import { HealthChip, termDays, termOf } from './customer'

const DAY = 86_400_000
const toUnit = (minor: string | number) => Number(minor) / 1e9

export function DashboardPage() {
  const { t } = useT()
  const [bots] = useBots()
  const [wallet] = useWallet()
  const [purchases] = usePurchases()
  const [catalog] = useLoad(() => api.catalog(), [])
  const items = bots.state === 'ok' ? bots.data.items : []
  const orders = purchases.state === 'ok' ? purchases.data.items : []
  const bal = wallet.state === 'ok' ? wallet.data.balance.spendable : null
  const unavailable = t('Unavailable')
  const count = (v: number) => (bots.state === 'ok' ? n(v) : bots.state === 'error' ? unavailable : '…')
  const topups = wallet.state === 'ok' ? wallet.data.topups.length : 0

  // spending in the wallet's own asset: completed, paid purchases
  const asset = bal?.asset ?? 'TON'
  const paid = useMemo(() => orders.filter((p) => p.state === 'completed' && !p.free && p.price?.asset === asset && Number(p.price.minor) > 0), [orders, asset])
  const spend30 = useMemo(() => paid.filter((p) => Date.now() - Date.parse(p.created_at) <= 30 * DAY).reduce((s, p) => s + Number(p.price.minor), 0), [paid])
  const spend30n = useMemo(() => paid.filter((p) => Date.now() - Date.parse(p.created_at) <= 30 * DAY).length, [paid])
  const fresh = bots.state === 'ok' && purchases.state === 'ok' && items.length === 0 && orders.length === 0
  const attention = items.filter(needsAttention).length
  const ending = items.filter((b) => termOf(b).phase === 'soon').length
  const running = items.filter((b) => b.health === 'healthy').length

  return (
    <div className="dash">
      <PageHeader title={t('Workspace overview')} lead={t('Your balance, bots and what needs you today.')} action={<LinkButton to="/new" icon={Plus}>{t('New bot')}</LinkButton>} />

      {fresh ? (
        <>
          <div className="dash-top">
            <BalanceHero bal={bal} state={wallet.state} spendSeries={paid} />
            <StartChecklist hasTopup={topups > 0 || (bal ? Number(bal.minor) > 0 : false)} />
          </div>
          <div className="dash-row">
            <StoreTeaser catalog={catalog} />
            <QuickActions />
          </div>
        </>
      ) : (
        <DashboardGrid className="customer-grid">
          <section className="tiles dash-kpis" aria-label={t('Status')}>
            <Stat icon={BotIcon} label={t('My bots')} to="/bots" value={count(items.length)} note={bots.state === 'ok' ? t('{n} running', { n: n(running) }) : undefined} />
            <Stat icon={TriangleAlert} tone={attention > 0 ? 'danger' : 'teal'} label={t('Needs attention')} to="/bots?filter=attention" value={count(attention)} note={bots.state === 'ok' && attention === 0 ? t('Everything is in order') : undefined} />
            <Stat icon={Clock3} tone="amber" label={t('Ending soon')} to="/bots?filter=ending" value={count(ending)} note={bots.state === 'ok' ? t('terms ending within 7 days') : undefined} />
            <Stat icon={Receipt} tone="violet" label={t('Spent in 30 days')} to="/purchases" value={purchases.state === 'ok' ? <MoneyText minor={spend30} asset={asset} /> : purchases.state === 'error' ? unavailable : '…'} note={purchases.state === 'ok' ? t('{n} purchases', { n: n(spend30n) }) : undefined} />
          </section>
          <SpendingCard paid={paid} asset={asset} state={purchases.state} />
          <BalanceHero bal={bal} state={wallet.state} spendSeries={paid} />
          <AttentionCard />
          <MyBots items={items} state={bots.state} />
          <QuickActions />
          <RecentOrders orders={orders} state={purchases.state} />
        </DashboardGrid>
      )}
    </div>
  )
}

// ── hero ───────────────────────────────────────────────────────────────────

function BalanceHero({ bal, state, spendSeries }: { bal: { asset: string; minor: string } | null; state: string; spendSeries: Purchase[] }) {
  const { t } = useT()
  // the glowing line is real: cumulative spending over the last 30 days (drawn only with >= 2 paid purchases)
  const line = useMemo(() => {
    const from = Date.now() - 30 * DAY
    const pts = spendSeries.filter((p) => Date.parse(p.created_at) >= from).sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at))
    let acc = 0
    return pts.map((p) => (acc += toUnit(p.price.minor)))
  }, [spendSeries])
  return (
    <section className={'hero dash-hero' + (line.length < 2 ? ' hero-wave' : '')} aria-labelledby="dash-bal">
      <div className="hero-label" id="dash-bal"><WalletIcon aria-hidden />{t('Wallet balance')}</div>
      <div className="hero-bal">{bal ? <MoneyText minor={bal.minor} asset={bal.asset} /> : state === 'error' ? t('Unavailable') : '…'}</div>
      <div className="hero-sub">{t('Top up with TON to buy and renew bots.')}</div>
      {line.length >= 2 && <div className="hero-line"><Spark fluid values={line} ariaLabel={t('Cumulative spending over 30 days')} color="var(--hero-line)" width={400} height={64} /></div>}
      <div className="hero-actions">
        <LinkButton to="/wallet" icon={Plus} variant="secondary" className="btn-hero">{t('Top up the wallet')}</LinkButton>
        <LinkButton to="/purchases" variant="secondary" className="btn-hero-ghost">{t('Purchases')}</LinkButton>
      </div>
    </section>
  )
}

// ── new customer: three steps, driven by real data ─────────────────────────

function StartChecklist({ hasTopup }: { hasTopup: boolean }) {
  const { t } = useT()
  const steps = [
    { n: 1, title: t('Top up your wallet'), text: t('Send TON to your wallet address; the balance appears here.'), to: '/wallet', cta: t('Top up the wallet'), done: hasTopup },
    { n: 2, title: t('Create a bot'), text: t('Pick a product and a plan, paste the token from @BotFather.'), to: '/new', cta: t('New bot'), done: false },
    { n: 3, title: t('Open the bot panel'), text: t('Manage your bot from its own panel once it is running.'), to: '/bots', cta: t('My bots'), done: false },
  ]
  const current = steps.find((s) => !s.done)?.n ?? 0
  return (
    <section className="card dash-start" aria-labelledby="dash-start">
      <CardHeader title={<span id="dash-start">{t('Get started in three steps')}</span>} lead={t('You have no bots yet. This is the shortest path.')} />
      <ol className="dash-steps">
        {steps.map((s) => (
          <li key={s.n} className={(s.done ? 'is-done ' : '') + (s.n === current ? 'is-now' : '')} aria-current={s.n === current ? 'step' : undefined}>
            <span className="dash-step-n">{s.done ? <CheckCircle2 aria-label={t('Done')} /> : n(s.n)}</span>
            <span className="dash-step-t"><strong>{s.title}</strong><span className="muted small">{s.text}</span></span>
            {s.n === current ? <LinkButton to={s.to} size="sm" variant={s.n === 2 ? 'primary' : 'secondary'}>{s.cta}</LinkButton> : <Link to={s.to} className="card-link">{s.cta}<ChevronLeft size={14} className="flip-ltr" aria-hidden /></Link>}
          </li>
        ))}
      </ol>
    </section>
  )
}

function StoreTeaser({ catalog }: { catalog: ReturnType<typeof useLoad<import('../api').Catalog>>[0] }) {
  const { t } = useT()
  const products = catalog.state === 'ok' ? catalog.data.products.slice(0, 4) : []
  return (
    <Card className="dash-bots">
      <CardHeader title={t('Bots you can build')} action={<Link to="/new" className="card-link">{t('Browse all')}<ChevronLeft size={14} className="flip-ltr" aria-hidden /></Link>} />
      {catalog.state === 'loading' && <Skeleton.List rows={3} />}
      {catalog.state === 'error' && <p className="muted">{t('Unavailable')}</p>}
      {catalog.state === 'ok' && products.length === 0 && <EmptyState icon={BotIcon} title={t('No products are on sale yet')} />}
      {products.length > 0 && (
        <ul className="dash-prod">
          {products.map((p) => {
            const free = p.plans.some((pl) => pl.price.minor === 0)
            return (
              <li key={p.id}>
                <Link to="/new" className="dash-prod-i">
                  <span className="dash-prod-ico"><BotIcon aria-hidden /></span>
                  <span className="dash-prod-t"><strong>{p.title}</strong><span className="muted small">{p.description}</span></span>
                  {free && <span className="chip chip-ok">{t('Free plan')}</span>}
                </Link>
              </li>
            )
          })}
        </ul>
      )}
    </Card>
  )
}

// ── bots with term progress ────────────────────────────────────────────────

function MyBots({ items, state }: { items: Instance[]; state: string }) {
  const { t } = useT()
  const rank = (b: Instance) => (b.health === 'unhealthy' ? 0 : needsAttention(b) ? 1 : 2)
  const list = [...items].sort((a, b) => rank(a) - rank(b)).slice(0, 8)
  return (
    <Card className="dash-bots" as="section">
      <CardHeader title={t('My bots')} lead={items.length > 8 ? t('Showing {n} of {total}', { n: n(8), total: n(items.length) }) : undefined} action={<Link to="/bots" className="card-link">{t('Manage bots')}<ChevronLeft size={14} className="flip-ltr" aria-hidden /></Link>} />
      {state === 'loading' && <Skeleton.List rows={3} />}
      {state === 'error' && <p className="muted">{t('Unavailable')}</p>}
      {state === 'ok' && items.length === 0 && <EmptyState icon={BotIcon} title={t('You have no bots yet')} action={<LinkButton to="/new" icon={Plus}>{t('Create your first bot')}</LinkButton>} />}
      {list.length > 0 && (
        <ul className="dash-botlist">
          {list.map((b) => {
            const { phase, days } = termOf(b)
            const total = termDays(b)
            const tone = phase === 'grace' || phase === 'expired' ? 'danger' : phase === 'soon' ? 'warn' : 'accent'
            return (
              <li key={b.id}>
                <Link to={'/bots/' + encodeURIComponent(b.id)} className="dash-bot">
                  <span className="dash-bot-ico"><BotIcon aria-hidden /></span>
                  <span className="dash-bot-id">
                    <strong>{b.title || '@' + b.username}</strong>
                    <span className="muted small">{b.username ? <bdi dir="ltr">{'@' + b.username}</bdi> : b.product_title}</span>
                  </span>
                  <span className="dash-bot-term">
                    {phase === 'none' ? <span className="muted small">{t('No end date')}</span> : phase === 'grace' ? <span className="small">{t('In the grace period')}</span> : phase === 'expired' ? <span className="small">{t('Ended')}</span> : (
                      <Progress size="sm" tone={tone} value={Math.min(days, total)} max={total} ariaLabel={t('{n} days left', { n: n(days) })} label={<span className="small">{t('{n} days left', { n: n(days) })}</span>} />
                    )}
                  </span>
                  <HealthChip health={b.health} />
                </Link>
              </li>
            )
          })}
        </ul>
      )}
    </Card>
  )
}

// ── attention ──────────────────────────────────────────────────────────────

function AttentionCard() {
  const { t } = useT()
  const me = useMe()
  return (
    <Card className="dash-attn" as="section">
      <CardHeader title={t('Needs your attention')} />
      <AlertCenterList me={me} />
    </Card>
  )
}

// ── spending ───────────────────────────────────────────────────────────────

function SpendingCard({ paid, asset, state }: { paid: Purchase[]; asset: string; state: string }) {
  const { t, lang } = useT()
  const [range, setRange] = useState<7 | 30 | 90>(30)
  const fmt = new Intl.DateTimeFormat(lang === 'fa' ? 'fa-IR-u-nu-latn' : 'en-US', { month: 'short', day: 'numeric' })
  const points = useMemo(() => {
    const key = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
    const by = new Map<number, number>()
    for (const p of paid) by.set(key(new Date(p.created_at)), (by.get(key(new Date(p.created_at))) ?? 0) + toUnit(p.price.minor))
    const today = new Date()
    return Array.from({ length: range }, (_, i) => {
      const d = new Date(today.getFullYear(), today.getMonth(), today.getDate() - range + 1 + i)
      return { label: fmt.format(d), value: by.get(key(d)) ?? 0 }
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [paid, range, lang])
  const total = points.reduce((s, p) => s + p.value, 0)
  return (
    <Card className="dash-spend" as="section">
      <CardHeader title={t('Spending')} lead={t('From your purchase history')} action={
        <div className="seg" role="group" aria-label={t('Date range')}>
          {([7, 30, 90] as const).map((v) => <button key={v} type="button" aria-pressed={range === v} onClick={() => setRange(v)}>{t('{n} days', { n: n(v) })}</button>)}
        </div>
      } />
      {state === 'loading' ? <Skeleton.List rows={3} /> : (
        <Bars items={points} height={178} highlightLast={false} format={(v) => n(v, { maximumFractionDigits: 2 })} ariaLabel={t('Spending per day in {asset}: {total} in {n} days', { asset, total: n(total, { maximumFractionDigits: 2 }), n: n(range) })} emptyText={t('No paid purchases in this period')} />
      )}
    </Card>
  )
}

// ── quick actions ──────────────────────────────────────────────────────────

function QuickActions() {
  const { t } = useT()
  const q = [
    { to: '/new', icon: Plus, label: t('New bot'), text: t('Pick a product and a plan'), tone: 'blue' },
    { to: '/wallet', icon: WalletIcon, label: t('Top up the wallet'), text: t('Add TON to your balance'), tone: 'teal' },
    { to: '/purchases', icon: Receipt, label: t('Purchases'), text: t('Orders and receipts'), tone: 'violet' },
    { to: '/advertise', icon: Megaphone, label: t('Advertise'), text: t('Campaigns for your channel'), tone: 'amber' },
  ]
  return (
    <Card className="dash-quick" as="section">
      <CardHeader title={t('Quick actions')} />
      <div className="dash-q">
        {q.map((x) => (
          <Link key={x.to} to={x.to} className={'dash-q-i q-' + x.tone}>
            <span className="dash-q-ico"><x.icon aria-hidden /></span>
            <strong>{x.label}</strong>
            <span className="muted small">{x.text}</span>
            <ArrowUpLeft className="dash-q-go flip-ltr" aria-hidden />
          </Link>
        ))}
      </div>
    </Card>
  )
}

// ── recent orders ──────────────────────────────────────────────────────────

function RecentOrders({ orders, state }: { orders: Purchase[]; state: string }) {
  const { t } = useT()
  const [status, setStatus] = useState<'all' | 'completed' | 'active' | 'failed'>('all')
  const group = (p: Purchase) => (p.state === 'completed' ? 'completed' : p.state === 'failed' || p.state === 'refused' ? 'failed' : 'active')
  const sorted = useMemo(() => [...orders].sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at)), [orders])
  const counts = { all: sorted.length, completed: sorted.filter((p) => group(p) === 'completed').length, active: sorted.filter((p) => group(p) === 'active').length, failed: sorted.filter((p) => group(p) === 'failed').length }
  const shown = sorted.filter((p) => status === 'all' || group(p) === status).slice(0, 7)
  const titleOf = (p: Purchase) => p.title || p.product_title || p.product
  const costOf = (p: Purchase) => (p.free ? t('Free') : p.price?.asset ? <MoneyText minor={p.price.minor} asset={p.price.asset} /> : '—')
  const seg: { id: typeof status; label: string }[] = [
    { id: 'all', label: t('All statuses') }, { id: 'active', label: t('In progress') }, { id: 'completed', label: t('Completed') }, { id: 'failed', label: t('Failed') },
  ]
  return (
    <section className="card pad-0 dash-orders" aria-labelledby="dash-orders">
      <div className="dash-orders-head">
        <h2 id="dash-orders">{t('Recent orders')}</h2>
        {orders.length > 0 && (
          <div className="seg" role="group" aria-label={t('Status')}>
            {seg.map((c) => <button key={c.id} type="button" aria-pressed={status === c.id} onClick={() => setStatus(c.id)}>{c.label} <span className="count">{n(counts[c.id])}</span></button>)}
          </div>
        )}
        <Link to="/purchases" className="card-link">{t('Purchases')}<ChevronLeft size={14} className="flip-ltr" aria-hidden /></Link>
      </div>
      <div>
        {state === 'loading' && <div className="dt-empty"><Skeleton.List rows={3} /></div>}
        {state === 'error' && <div className="dt-empty muted">{t('Unavailable')}</div>}
        {state === 'ok' && orders.length === 0 && <EmptyState icon={Receipt} title={t('No orders yet')} action={<LinkButton to="/new" icon={Plus}>{t('Create your first bot')}</LinkButton>} />}
        {state === 'ok' && orders.length > 0 && shown.length === 0 && <div className="dt-empty muted" role="status">{t('No purchases match this filter.')}</div>}
        {shown.length > 0 && (
          <>
            <table className="dash-orders-table">
              <thead><tr><th scope="col">{t('Product')}</th><th scope="col">{t('Date')}</th><th scope="col" className="num">{t('Amount')}</th><th scope="col">{t('Status')}</th></tr></thead>
              <tbody>
                {shown.map((p) => (
                  <tr key={p.id}>
                    <td><strong>{titleOf(p)}</strong>{p.plan_title && <span className="muted small"> · {latinDigits(p.plan_title)}</span>}</td>
                    <td><DateText iso={p.created_at} /></td>
                    <td className="num">{costOf(p)}</td>
                    <td><StateChip p={p} /></td>
                  </tr>
                ))}
              </tbody>
            </table>
            <ul className="dt-cards dash-orders-cards">
              {shown.map((p) => (
                <li key={p.id} className="dt-card">
                  <div className="dt-card-main">
                    <div className="dt-line1"><span className="dt-primary">{titleOf(p)}</span><StateChip p={p} /></div>
                    <div className="dt-meta"><span><DateText iso={p.created_at} /></span><span>{costOf(p)}</span></div>
                  </div>
                </li>
              ))}
            </ul>
          </>
        )}
      </div>
    </section>
  )
}
