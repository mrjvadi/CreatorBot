import { useState } from 'react'
import { AlertTriangle, Boxes, Bot as BotIcon, Check, Cpu, MemoryStick, Package as PackageIcon, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { packages, formKey, type PackageItem, type PackageLimit, type PackagePlan } from '../api'
import { useT } from '../i18n'
import { n, useLoad } from '../lib'
import { Badge, Button, Confirm, DateText, EmptyState, ErrorState, LinkButton, MoneyText, Notice, PageHeader, Skeleton, StatusChip, useToast, type Tone } from '../ui'
import { Progress } from '../chart'
import { useApiError } from './customer'
import '../styles/pages/packages.css'

// Resource packages (creator/PACKAGES.md): buy a package, create bots inside it
// until a limit is hit. All rules live in creator; this page only shows them.

export const PKG_CHOICE = 'panel.newbot.package'

const REASON_TEXT: Record<string, string> = {
  package_bots_limit: 'This package has reached its bot limit.',
  package_ram_limit: 'This package has reached its RAM limit.',
  package_cpu_limit: 'This package has reached its CPU limit.',
  package_expired: 'This package has expired; renew it to create bots.',
  product_not_allowed: 'This package does not include this kind of bot.',
  server_full: 'Our servers are full right now. This is not a problem with your package; try again a little later.',
  no_capacity: 'There is no free room at the moment. Try again later.',
  no_capacity_free: 'The free servers are full right now. Try again later.',
  limit_per_user: 'You already have the most packages of this kind that are allowed.',
  package_renews_together: 'This bot is part of a package. Renew or cancel the package instead.',
}

// usePackageError: the package reasons first, then the console's usual wording.
export function usePackageError(): (e: unknown) => string {
  const { t } = useT()
  const base = useApiError()
  return (e) => {
    const r = (e as { reason?: string })?.reason ?? ''
    const key = REASON_TEXT[r]
    return key ? t(key) : base(e)
  }
}

export function limitText(t: (k: string) => string, l: PackageLimit | undefined): string {
  return l === 'bots' ? t('the number of bots') : l === 'ram' ? t('RAM') : l === 'cpu' ? t('CPU') : ''
}

export function ramText(t: (k: string, p?: Record<string, string | number>) => string, mb: number): string {
  return mb >= 1024 ? t('{n} GB', { n: n(mb / 1024, { maximumFractionDigits: 1 }) }) : t('{n} MB', { n: n(mb) })
}
export function cpuText(t: (k: string, p?: Record<string, string | number>) => string, millis: number): string {
  return t('{n} cores', { n: n(millis / 1000, { maximumFractionDigits: 2 }) })
}

export function daysLeft(iso: string): number {
  return Math.max(0, Math.ceil((new Date(iso).getTime() - Date.now()) / 86_400_000))
}

const STATE_TONE: Record<string, Tone> = { active: 'ok', grace: 'warn', expired: 'danger', cancelled: 'neutral' }

function Bar({ icon: Icon, label, used, total, text }: { icon: typeof Cpu; label: string; used: number; total: number; text: string }) {
  const pct = total > 0 ? Math.min(100, Math.round((used / total) * 100)) : 0
  return (
    <div className={'pk-bar' + (pct >= 100 ? ' is-full' : '')}>
      <span className="pk-bar-i"><Icon size={16} aria-hidden /></span>
      <Progress
        value={used}
        max={total}
        auto
        ariaLabel={label}
        label={label}
        valueText={<span className="pk-bar-v">{text}{pct >= 100 && <AlertTriangle size={14} aria-hidden />}</span>}
      />
    </div>
  )
}

export function PackageBars({ p }: { p: PackageItem }) {
  const { t } = useT()
  return (
    <div className="pk-bars">
      <Bar icon={BotIcon} label={t('Bots')} used={p.used.bots} total={p.plan.max_bots} text={t('{a} of {b}', { a: n(p.used.bots), b: n(p.plan.max_bots) })} />
      <Bar icon={MemoryStick} label={t('RAM')} used={p.used.ram_mb} total={p.plan.ram_mb} text={t('{a} of {b}', { a: ramText(t, p.used.ram_mb), b: ramText(t, p.plan.ram_mb) })} />
      <Bar icon={Cpu} label={t('CPU')} used={p.used.cpu_millis} total={p.plan.cpu_millis} text={t('{a} of {b}', { a: cpuText(t, p.used.cpu_millis), b: cpuText(t, p.plan.cpu_millis) })} />
    </div>
  )
}

export function PackagesPage() {
  const { t } = useT()
  const [list, reload] = useLoad(() => packages.list(), [])
  const [cat] = useLoad(() => packages.catalog(), [])
  const titles: Record<string, string> = {}
  if (cat.state === 'ok') {
    for (const q of cat.data.product_quotas ?? []) titles[q.product] = q.title
    for (const pl of cat.data.plans) for (const x of pl.products) titles[x.slug] = x.title
  }
  return (
    <>
      <PageHeader title={t('Packages')} lead={t('Buy room for several bots at once, then create bots inside it.')} action={<LinkButton to="/new" icon={Plus}>{t('New bot')}</LinkButton>} />
      {list.state === 'loading' && <Skeleton.List rows={2} />}
      {list.state === 'error' && <ErrorState error={list.error} onRetry={reload} />}
      {list.state === 'ok' && (
        <>
          {(list.data.orders ?? []).filter((o) => o.state === 'requested' || o.state === 'held').map((o) => (
            <Notice key={o.id} tone="info">{t('Your order for {plan} is being processed.', { plan: o.plan_title })}</Notice>
          ))}
          <section className="pk-list" aria-label={t('My packages')}>
            <h2 className="pk-h">{t('My packages')}</h2>
            {list.data.items.length === 0 ? (
              <EmptyState icon={Boxes} title={t('You have no package yet')}>{t('Pick one below; you can create bots in it right after.')}</EmptyState>
            ) : (
              list.data.items.map((p) => <PackageCard key={p.id} p={p} reload={reload} titles={titles} />)
            )}
          </section>
        </>
      )}
      {cat.state === 'ok' && cat.data.plans.length > 0 && <BuyPackages plans={cat.data.plans} onBought={reload} />}
    </>
  )
}

function PackageCard({ p, reload, titles }: { p: PackageItem; reload: () => void; titles: Record<string, string> }) {
  const [all, setAll] = useState(false)
  const { t, tn } = useT()
  const err = usePackageError()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  const [removing, setRemoving] = useState<string | null>(null)
  const [renewing, setRenewing] = useState(false)
  const bots = p.bots
  const left = daysLeft(p.state === 'grace' ? p.grace_until : p.expires_at)
  const running = p.state === 'active' || p.state === 'grace'
  async function act(fn: () => Promise<unknown>, ok: string) {
    setBusy(true)
    try {
      await fn()
      toast('ok', ok)
      reload()
    } catch (e) {
      toast('error', err(e))
    } finally {
      setBusy(false)
      setRenewing(false)
      setRemoving(null)
    }
  }
  const target = bots.find((b) => (b.public_id || b.instance) === removing)
  return (
    <article className={'card pk-card' + (running ? '' : ' pk-off') + (running && p.full ? ' pk-limit' : '')}>
      <div className="pk-top">
        <span className="pk-ico"><PackageIcon size={20} aria-hidden /></span>
        <div className="pk-top-t">
          <h3>{p.plan.title}</h3>
          <p className="muted small">
            {p.state === 'expired' || p.state === 'cancelled'
              ? t('Ended') + ' '
              : p.state === 'grace'
                ? t('In grace period, {n} left', { n: tn('{n} day', '{n} days', left, { n: n(left) }) }) + ' · '
                : tn('{n} day left', '{n} days left', left, { n: n(left) }) + ' · '}
            <DateText iso={p.state === 'grace' ? p.grace_until : p.expires_at} style="date" />
          </p>
        </div>
        <span className="pk-chips">
          <StatusChip tone={STATE_TONE[p.state] ?? 'neutral'}>{t(p.state === 'active' ? 'Active' : p.state === 'grace' ? 'Grace period' : 'Ended')}</StatusChip>
          {p.cancelled && running && <Badge tone="warn">{t('Will not renew')}</Badge>}
        </span>
      </div>
      <div className="pk-body">
      <div className="pk-usage">
      <PackageBars p={p} />
      {running && p.full && <Notice tone="warn">{t('This package is full: {limit}. Buy another package to add more bots.', { limit: limitText(t, p.full) })}</Notice>}
      </div>
      <ul className="pk-bots" aria-label={t('Bots in this package')}>
        {bots.length === 0 && <li className="muted small">{t('No bots in this package yet.')}</li>}
        {(all ? bots : bots.slice(0, 5)).map((b) => (
          <li key={b.public_id || b.instance || b.username}>
            <BotIcon size={16} aria-hidden />
            <span className="pk-bot-n">
              {b.instance || b.public_id ? <a href={'#/bots/' + encodeURIComponent(b.public_id || b.instance)}>{b.title || b.username}</a> : <span>{b.title || b.username}</span>}
              <span className="pk-bot-s small">
                <bdi className="mono muted">@{b.username}</bdi>
                {b.creating ? <Badge tone="info">{t('Being set up')}</Badge> : <span className="muted">{titles[b.product] || b.product}</span>}
              </span>
            </span>
            {!b.creating && (b.public_id || b.instance) && (
              <Button variant="ghost" size="sm" icon={Trash2} disabled={busy} onClick={() => setRemoving(b.public_id || b.instance)}>{t('Remove')}</Button>
            )}
          </li>
        ))}
        {bots.length > 5 && (
          <li className="pk-more"><Button variant="ghost" size="sm" onClick={() => setAll(!all)}>{all ? t('Show fewer') : t('Show all {n}', { n: n(bots.length) })}</Button></li>
        )}
      </ul>
      </div>
      <div className="pk-actions">
        {p.state === 'active' && (
          <LinkButton to="/new" icon={Plus} variant={p.full ? 'secondary' : 'primary'} className="pk-new">
            {t('Create a bot')}
          </LinkButton>
        )}
        {p.plan.renewable && !p.cancelled && p.state !== 'expired' && (
          <Button variant="secondary" icon={RefreshCw} disabled={busy} onClick={() => setRenewing(true)}>{t('Renew')}</Button>
        )}
        {running && p.plan.renewable && !p.cancelled && <Button variant="ghost" disabled={busy} onClick={() => void act(() => packages.renewal(p.id, 'cancel'), t('Renewal cancelled'))}>{t('Stop renewing')}</Button>}
        {running && p.cancelled && p.plan.renewable && <Button variant="ghost" disabled={busy} onClick={() => void act(() => packages.renewal(p.id, 'resume'), t('Renewal resumed'))}>{t('Resume renewing')}</Button>}
      </div>
      <Confirm
        open={renewing}
        danger={false}
        title={t('Renew {plan}', { plan: p.plan.title })}
        body={<p>{p.plan.free ? t('This renewal is free.') : <>{t('This renews the package and all its bots for another term and charges')} <MoneyText minor={p.plan.price.minor} asset={p.plan.price.asset} />.</>}</p>}
        confirmLabel={t('Renew')}
        busy={busy}
        onClose={() => setRenewing(false)}
        onConfirm={() => void act(() => packages.renew(p.id, formKey()), t('Renewal requested'))}
      />
      <Confirm
        open={!!target}
        title={t('Remove {name}?', { name: target ? '@' + target.username : '' })}
        consequence={t('The bot stops and its data is deleted, the same as when a bot ends. This cannot be undone. Its place in the package becomes free.')}
        typeToConfirm={target?.username}
        confirmLabel={t('Remove the bot')}
        busy={busy}
        onClose={() => setRemoving(null)}
        onConfirm={() => target && void act(() => packages.removeBot(target.public_id || target.instance, target.username), t('The bot was removed'))}
      />
    </article>
  )
}

export function PlanFacts({ p }: { p: PackagePlan }) {
  const { t, tn } = useT()
  const line = (text: string) => (
    <li><Check size={15} aria-hidden /><span>{text}</span></li>
  )
  return (
    <ul className="pk-facts">
      {line(tn('{n} bot', '{n} bots', p.max_bots, { n: n(p.max_bots) }))}
      {line(t('{a} RAM', { a: ramText(t, p.ram_mb) }))}
      {line(t('{a} CPU', { a: cpuText(t, p.cpu_millis) }))}
      {line(p.all_products ? t('Any kind of bot') : p.products.map((x) => x.title).join('، '))}
      {line(p.renewable ? t('Can be renewed') : t('One term only'))}
    </ul>
  )
}

export function fullMessage(t: (k: string) => string, p: PackagePlan): string {
  return p.free ? t('The free servers are full right now. Try again later.') : t('We have no free room right now. Try again later.')
}

function BuyPackages({ plans, onBought }: { plans: PackagePlan[]; onBought: () => void }) {
  const { t, tn } = useT()
  const err = usePackageError()
  const toast = useToast()
  const [pick, setPick] = useState<PackagePlan | null>(null)
  const [busy, setBusy] = useState(false)
  const [key, setKey] = useState(formKey)
  async function buy() {
    if (!pick) return
    setBusy(true)
    try {
      const o = await packages.buy(pick.id, key)
      if (o.state === 'refused' || o.state === 'failed') toast('error', t('Your balance is not enough.'))
      else toast('ok', t('Package requested'))
      setPick(null)
      setKey(formKey())
      onBought()
    } catch (e) {
      toast('error', err(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <section className="pk-buy" aria-labelledby="pk-buy-h">
      <h2 className="pk-h" id="pk-buy-h">{t('Buy a package')}</h2>
      <div className="pk-plans">
        {plans.map((p) => (
          <article key={p.id} className={'card pk-plan' + (p.full ? ' pk-full' : '')}>
            <div className="pk-plan-t">
              <h3>{p.title}</h3>
              {p.full ? <Badge tone="warn">{t('Currently full')}</Badge> : p.free ? <Badge tone="ok">{t('Free')}</Badge> : null}
            </div>
            <div className="pk-price">
              {p.free ? <strong>{t('Free')}</strong> : <strong><MoneyText minor={p.price.minor} asset={p.price.asset} /></strong>}
              <span className="muted small">{tn('for {days} day', 'for {days} days', p.term_days, { days: n(p.term_days) })}</span>
            </div>
            <PlanFacts p={p} />
            {p.full && <p className="small pk-fullmsg">{fullMessage(t, p)}</p>}
            <Button block disabled={p.full} onClick={() => setPick(p)}>
              {p.free ? t('Get it free') : t('Buy')}
            </Button>
          </article>
        ))}
      </div>
      <Confirm
        open={!!pick}
        danger={false}
        title={pick ? t('Buy {plan}', { plan: pick.title }) : ''}
        body={pick && <p>{pick.free ? t('This package is free.') : <>{t('This charges')} <MoneyText minor={pick.price.minor} asset={pick.price.asset} /> {t('from your wallet. Nothing is created until you add a bot.')}</>}</p>}
        confirmLabel={t('Confirm')}
        busy={busy}
        onClose={() => setPick(null)}
        onConfirm={() => void buy()}
      />
    </section>
  )
}

export { PackageIcon }
