import { useEffect, useState } from 'react'
import { EntryLinkButton } from './EntryLink'
import { Bot as BotIcon, CalendarClock, ExternalLink, Info, Layers, Lock, PackageCheck, RefreshCw, Replace, Star, Tag } from 'lucide-react'
import { api, formKey, type Instance, type Wallet } from '../api'
import { useT } from '../i18n'
import { botStart, money, n, when, Link, useLoad } from '../lib'
import { Button, Card, CardHeader, Confirm, CopyField, DateText, Dialog, ErrorState, LinkButton, Notice, Skeleton, Stat, StatusChip, Tabs, useToast } from '../ui'
import { BotVersionsDialog, WithdrawnBanner } from './BotVersions'
import { BotSwapDialog } from './BotSwap'
import { DomainsCard } from './Domains'
import { EarningsCard } from './Earnings'
import { HealthChip, termDays, termOf, useApiError, useBotLinks, useLive } from './customer'
import { useMe } from '../App'
import { usePlatformSeats } from './botSeats'
import { BotAIPane } from './ai/BotAI'

// ── tabs (deep link: #/bots/<id>?tab=domains) ──────────────────────────────

type TabId = 'overview' | 'renew' | 'versions' | 'domains' | 'earnings' | 'ai'
const TAB_IDS: TabId[] = ['overview', 'renew', 'versions', 'domains', 'earnings', 'ai']
// Older or shorter spellings that may sit in bookmarks and messages.
const TAB_ALIAS: Record<string, TabId> = { renewal: 'renew', billing: 'renew', payment: 'renew', version: 'versions', token: 'versions', swap: 'versions', domain: 'domains', address: 'domains', earn: 'earnings', income: 'earnings' }

function readTab(): TabId {
  const q = new URLSearchParams(window.location.hash.split('?')[1] ?? '')
  const raw = (q.get('tab') ?? '').toLowerCase()
  const hit = TAB_IDS.find((x) => x === raw) ?? TAB_ALIAS[raw]
  if (hit) return hit
  // a bare flag such as ?renew or ?domains
  for (const k of q.keys()) {
    const key = k.toLowerCase()
    const f = TAB_IDS.find((x) => x === key) ?? TAB_ALIAS[key]
    if (f) return f
  }
  return 'overview'
}

function useTab(): [TabId, (t: TabId) => void] {
  const [tab, setTab] = useState<TabId>(readTab)
  useEffect(() => {
    const on = () => setTab(readTab())
    window.addEventListener('hashchange', on)
    return () => window.removeEventListener('hashchange', on)
  }, [])
  function change(next: TabId) {
    setTab(next)
    const [path = '', query = ''] = window.location.hash.split('?')
    const q = new URLSearchParams(query)
    for (const k of [...q.keys()]) if (k !== 'tab' && (TAB_IDS.includes(k as TabId) || k in TAB_ALIAS)) q.delete(k)
    if (next === 'overview') q.delete('tab')
    else q.set('tab', next)
    const qs = q.toString()
    window.history.replaceState(null, '', window.location.pathname + window.location.search + path + (qs ? '?' + qs : ''))
  }
  return [tab, change]
}

export function BotPage({ id }: { id: string }) {
  const { t } = useT()
  // A starting bot is polled until it is up: the person is waiting for it.
  const [b, reload, set] = useLive(() => api.instance(id), [id], (d) => d.health === 'starting' || d.upgrade?.state === 'pending' || d.upgrade?.state === 'upgrading')
  // A link made before bots had a public id (Telegram messages, bookmarks):
  // carry on under the public one so the address bar never shows the old id.
  useEffect(() => {
    if (b.state === 'ok' && b.data.id && b.data.id !== id) {
      const q = window.location.hash.split('?')[1]
      window.location.replace('#/bots/' + encodeURIComponent(b.data.id) + (q ? '?' + q : ''))
    }
  }, [b, id])
  if (b.state === 'loading') return <Skeleton.Page />
  if (b.state === 'error')
    return (
      <>
        <BackLink />
        <ErrorState title={t('This bot could not be opened')} error={b.error} onRetry={reload} />
      </>
    )
  return <View b={b.data} reload={reload} set={set} />
}

function BackLink() {
  const { t } = useT()
  return (
    <nav className="crumbs bot-crumb" aria-label={t('My bots')}>
      <Link to="/bots">
        <span>{t('Back to {page}', { page: t('My bots') })}</span>
      </Link>
    </nav>
  )
}

function View({ b, reload, set }: { b: Instance; reload: () => void; set: (i: Instance) => void }) {
  const { t } = useT()
  const me = useMe()
  const [tab, setTab] = useTab()
  const [cfg] = useLoad(api.config, [])
  // Only products with a public web page have an address to manage.
  const [domains] = useLoad(() => api.domains(b.id), [b.id])
  const hasAddress = !(domains.state === 'ok' && domains.data.domains_unsupported)
  const hasAI = cfg.state === 'ok' && !!cfg.data.ai_products?.includes(b.product)
  const { phase } = termOf(b)
  const canRenew = b.renewable && !b.package
  const banner = (() => {
    if (phase === 'expired')
      return (
        <Notice tone="error" title={t('This bot has ended')} action={canRenew ? <Button size="sm" variant="secondary" onClick={() => setTab('renew')}>{t('Renew')}</Button> : undefined}>
          {t('The term is over. Renew to bring it back; the panel is closed until then.')}
        </Notice>
      )
    if (phase === 'grace')
      return (
        <Notice tone="warn" title={t('Renew by {when}', { when: when(b.grace_until, 'date') })} action={canRenew ? <Button size="sm" variant="secondary" onClick={() => setTab('renew')}>{t('Renew')}</Button> : undefined}>
          {t('The bot will be switched off after that.')}
        </Notice>
      )
    if (b.health === 'unhealthy')
      return (
        <Notice tone="error" title={t('This bot could not be started')} action={<Button size="sm" variant="secondary" onClick={reload}>{t('Try again')}</Button>}>
          {t('If it keeps happening, contact support.')}
        </Notice>
      )
    if (b.health === 'starting') return <Notice tone="info">{t('The bot is starting; this usually takes under a minute.')}</Notice>
    const up = b.upgrade
    if (up && up.state === 'upgrading') return <Notice tone="info">{t('The bot is being updated to version {v}.', { v: up.target })}</Notice>
    if (up && up.state === 'pending') return <Notice tone="info">{t('The update will be applied soon')}</Notice>
    if (up && (up.state === 'rolled_back' || up.state === 'failed') && b.plan_version !== b.version) return <Notice tone="info">{t('The bot keeps running its current version. The update did not go through and our team is looking into it.')}</Notice>
    return null
  })()
  const tabs = [
    { id: 'overview', label: t('Overview') },
    { id: 'renew', label: t('Renewal and payment') },
    { id: 'versions', label: t('Version and token') },
    ...(hasAddress ? [{ id: 'domains', label: t('Domain') }] : []),
    ...(me.ads ? [{ id: 'earnings', label: t('Earnings') }] : []),
    ...(hasAI ? [{ id: 'ai', label: t('AI') }] : []),
  ]
  const shown = tabs.some((x) => x.id === tab)
  const active: TabId = shown ? tab : 'overview'
  return (
    <div className="bot-page">
      <BackLink />
      <div aria-live="polite" className="bot-banner">{banner}</div>
      <Hero b={b} />
      <Tabs items={tabs} value={active} onChange={(x) => setTab(x as TabId)} label={t('Bot sections')} />
      <div className="bot-pane" role="tabpanel" aria-label={tabs.find((x) => x.id === active)?.label}>
        {active === 'overview' && <OverviewTab b={b} go={setTab} />}
        {active === 'renew' && <RenewTab key={b.id} b={b} set={set} />}
        {active === 'versions' && <VersionsTab b={b} reload={reload} />}
        {active === 'domains' && <DomainsCard id={b.id} product={b.product} publicURL={b.public_url ?? ''} />}
        {active === 'earnings' && me.ads && (
          <>
            <EarningsCard id={b.id} free={b.free} />
            <div>
              <LinkButton to={`/bots/${encodeURIComponent(b.id)}/reports`} variant="secondary" size="sm">
                {t('Ad reports of this bot')}
              </LinkButton>
            </div>
          </>
        )}
        {active === 'ai' && <BotAIPane key={b.id} id={b.id} />}
      </div>
    </div>
  )
}

// ── hero ───────────────────────────────────────────────────────────────────

function Hero({ b }: { b: Instance }) {
  const { t, tn } = useT()
  const { phase, days } = termOf(b)
  const total = termDays(b)
  const inTerm = phase === 'ok' || phase === 'soon'
  const used = Math.min(total, Math.max(0, total - days))
  const name = b.title || '@' + b.username
  const subtitle = [b.product_title || b.product, b.plan_title].filter(Boolean).join(' · ')
  return (
    <section className={'hero bot-hero phase-' + phase} aria-labelledby="bot-h">
      <div className="bh-main">
        <span className="bh-ico" aria-hidden>
          <BotIcon />
        </span>
        <div className="bh-id">
          <h1 id="bot-h" tabIndex={-1}>{name}</h1>
          <div className="bh-meta">
            <bdi dir="ltr" className="mono">@{b.username}</bdi>
            <HealthChip health={b.health} />
            {subtitle && <span className="bh-plan">{subtitle}</span>}
          </div>
        </div>
      </div>
      <div className="bh-term">
        {phase === 'none' && <div className="bh-days"><b>{b.free ? t('Free') : t('No end date')}</b>{b.free && <span>{t('No end date')}</span>}</div>}
        {inTerm && (
          <>
            <div className="bh-days">
              <b>{n(days)}</b>
              <span>{tn('day left', 'days left', days, { n: n(days) })}</span>
            </div>
            <div className="bh-bar" role="progressbar" aria-valuemin={0} aria-valuemax={total} aria-valuenow={used} aria-label={t('Term used')}>
              <i style={{ inlineSize: `${(used / Math.max(1, total)) * 100}%` }} />
            </div>
          </>
        )}
        {phase === 'grace' && <div className="bh-days warn"><b>{t('Grace period until {when}', { when: when(b.grace_until, 'date') })}</b></div>}
        {phase === 'expired' && <div className="bh-days warn"><b>{t('Ended')}</b></div>}
      </div>
      <div className="hero-actions bh-actions">
        {b.ready ? (
          <LinkButton href={b.panel} icon={ExternalLink} variant="secondary" className="btn-hero">
            {t('Open the bot panel')}
          </LinkButton>
        ) : (
          <Button variant="secondary" className="btn-hero" icon={ExternalLink} disabled disabledReason={t('The panel opens once the bot is running.')}>
            {t('Open the bot panel')}
          </Button>
        )}
        {b.ready && <EntryLinkButton id={b.id} className="btn-hero-ghost" />}
      </div>
    </section>
  )
}

// ── overview tab ───────────────────────────────────────────────────────────

function OverviewTab({ b, go }: { b: Instance; go: (t: TabId) => void }) {
  const { t, tn } = useT()
  const links = useBotLinks()
  const seats = usePlatformSeats(b, useMe().ads)
  const { phase } = termOf(b)
  const total = termDays(b)
  const creatorLink = botStart(b.id) ? links.creator(botStart(b.id)) : ''
  return (
    <div className="bot-over">
      <div className="bot-kpis">
        <Stat icon={Layers} label={t('Plan')} text value={b.plan_title} tone="blue" note={b.free ? t('Free') : <>{<span className="num">{money(b.price.minor, b.price.asset)}</span>} {tn('per {days} day', 'per {days} days', total, { days: n(total) })}</>} />
        <Stat icon={CalendarClock} label={t('Subscription ends')} text value={phase === 'none' ? t('No end date') : <DateText iso={b.expires_at} style="relative" />} tone={phase === 'expired' ? 'danger' : phase === 'grace' || phase === 'soon' ? 'amber' : 'teal'} note={phase === 'none' ? undefined : <DateText iso={b.expires_at} style="date" />} />
        <Stat icon={PackageCheck} label={t('Running version')} text value={<bdi dir="ltr" className="mono">{b.version}</bdi>} tone="violet" note={<button type="button" className="linkish" onClick={() => go('versions')}>{t('Change bot version')}</button>} />
        <Stat icon={Lock} label={t('Platform membership buttons')} value={seats === null ? '…' : n(seats)} tone="plain" note={seats === null ? undefined : tn('{n} button active', '{n} buttons active', seats, { n: n(seats) })} />
      </div>
      <div className="bot-over-grid">
        <Platform b={b} seats={seats} />
        <Card as="section">
          <CardHeader title={t('Technical information')} />
          <div className="stack-sm">
            <dl className="bot-facts">
              <div><dt>{t('Created')}</dt><dd><DateText iso={b.created_at} style="datetime" /></dd></div>
              <div><dt>{t('Renewals')}</dt><dd>{n(b.renewals)}</dd></div>
            </dl>
            <CopyField label={t('Bot ID')} value={b.id} />
            {b.server && <CopyField label={t('Server')} value={b.server} />}
            {creatorLink && (
              <LinkButton href={creatorLink} external variant="secondary" icon={ExternalLink}>
                {t('In the creator bot')}
              </LinkButton>
            )}
          </div>
        </Card>
      </div>
    </div>
  )
}

// ── renewal tab ────────────────────────────────────────────────────────────

function RenewTab({ b, set }: { b: Instance; set: (i: Instance) => void }) {
  const { t, tn } = useT()
  const toast = useToast()
  const errText = useApiError()
  const [renewOpen, setRenewOpen] = useState(false)
  const [cancelOpen, setCancelOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [key] = useState(formKey)
  const [wallet, setWallet] = useState<Wallet | null>(null)
  const { phase, days } = termOf(b)
  const total = termDays(b)
  const used = Math.min(total, Math.max(0, total - days))
  const inTerm = phase === 'ok' || phase === 'soon'
  const urgent = phase === 'grace' || phase === 'expired'
  const cost = b.free ? 0 : Number(b.price.minor)
  const spendable = wallet ? Number(wallet.balance.spendable.minor || 0) : null
  const short = spendable !== null && cost > spendable
  const base = Math.max(Date.now(), new Date(b.expires_at).getTime() || 0)
  const newEnd = new Date(base + total * 86_400_000).toISOString()

  useEffect(() => {
    if (!renewOpen) return
    api.wallet().then(setWallet, () => setWallet(null))
  }, [renewOpen])

  async function renew() {
    setBusy(true)
    try {
      const p = await api.renew(b.id, key)
      setRenewOpen(false)
      if (p.state === 'refused' || p.state === 'failed') toast('error', t('The renewal did not go through. Your balance was not charged.'))
      else toast('ok', t('Renewal requested'))
      set(await api.instance(b.id))
    } catch (e) {
      toast('error', errText(e))
    } finally {
      setBusy(false)
    }
  }
  async function toggleAuto(on: boolean) {
    setBusy(true)
    try {
      set(on ? await api.renewalResume(b.id) : await api.renewalCancel(b.id))
      setCancelOpen(false)
      toast('ok', on ? t('Automatic renewal is on again') : t('Automatic renewal is off'))
    } catch (e) {
      toast('error', errText(e))
    } finally {
      setBusy(false)
    }
  }

  const renewLabel = b.free ? t('Renew (free)') : t('Renew for {price}', { price: money(b.price.minor, b.price.asset) })
  return (
    <div className="bot-renew">
      <Card as="section">
        <CardHeader title={t('Subscription and renewal')} lead={b.plan_title} />
        <dl className="bot-facts">
          <div>
            <dt>{t('Plan')}</dt>
            <dd>{b.free ? t('Free') : <>{<span className="num">{money(b.price.minor, b.price.asset)}</span>} <span className="muted">{tn('per {days} day', 'per {days} days', total, { days: n(total) })}</span></>}</dd>
          </div>
          <div>
            <dt>{t('Subscription ends')}</dt>
            <dd>{phase === 'none' ? t('No end date') : <><DateText iso={b.expires_at} style="date" /> <span className="muted"><DateText iso={b.expires_at} style="relative" /></span></>}</dd>
          </div>
          <div>
            <dt>{t('Created')}</dt>
            <dd><DateText iso={b.created_at} style="date" /> <span className="muted">{tn('{n} renewal', '{n} renewals', b.renewals, { n: n(b.renewals) })}</span></dd>
          </div>
        </dl>
        {inTerm && (
          <div className="bot-term">
            <div className="bar-track" role="progressbar" aria-valuemin={0} aria-valuemax={total} aria-valuenow={used} aria-label={t('Term used')}>
              <div className="bar-fill" style={{ width: `${(used / Math.max(1, total)) * 100}%` }} />
            </div>
            <span className="small muted">{t('{used} of {total} days used', { used: n(used), total: n(total) })}</span>
          </div>
        )}
        <div className="bot-renew-act">
          {b.package ? (
            <>
              <p className="muted">{t('This bot is part of a package. Its term and renewal are the package’s.')}</p>
              <LinkButton to="/packages" variant="secondary">{t('Open my packages')}</LinkButton>
            </>
          ) : b.renewable ? (
            <>
              <Button icon={RefreshCw} onClick={() => setRenewOpen(true)} disabled={b.health === 'starting'} disabledReason={b.health === 'starting' ? t('You can renew once the bot is running.') : undefined}>
                {renewLabel}
              </Button>
              <p className="hint">{t('Extend by {days} days', { days: n(total) })}</p>
            </>
          ) : (
            <p className="muted">{t('This plan is not renewed.')}</p>
          )}
        </div>
      </Card>

      {b.renewable && !b.package && (
        <Card as="section">
          <div className="bot-switch-row">
            <div>
              <h2>{t('Automatic renewal')} {b.cancelled && <StatusChip tone="neutral">{t('Off')}</StatusChip>}</h2>
              {!b.cancelled ? (
                /* Honest until creator runs renewals itself (AUTO_RENEWAL_ENABLED); creatorbot says the same. */
                <p>{t('Automatic renewal does not run yet. Renew by hand before the term ends.')}</p>
              ) : (
                <p>{urgent ? t('Automatic renewal is off. Renew by hand to keep the bot.') : t('The bot works until the end of the paid term, then stops. You can turn this back on until then.')}</p>
              )}
            </div>
            {!b.cancelled && !urgent && (
              <Button variant="danger" size="sm" onClick={() => setCancelOpen(true)}>
                {t('Turn off automatic renewal')}
              </Button>
            )}
            {b.cancelled && inTerm && (
              <Button variant="secondary" size="sm" loading={busy} onClick={() => void toggleAuto(true)}>
                {t('Turn automatic renewal back on')}
              </Button>
            )}
          </div>
        </Card>
      )}

      <Dialog
        open={renewOpen}
        onClose={() => setRenewOpen(false)}
        title={renewLabel}
        icon={Info}
        actions={
          <>
            <Button variant="secondary" onClick={() => setRenewOpen(false)}>
              {t('Cancel')}
            </Button>
            {short ? (
              <LinkButton to="/wallet" variant="primary">
                {t('Top up your wallet')}
              </LinkButton>
            ) : (
              <Button loading={busy} onClick={() => void renew()} data-initial="">
                {t('Confirm renewal')}
              </Button>
            )}
          </>
        }
      >
        <dl className="rn-lines">
          <div>
            <dt>{t('Price')}</dt>
            <dd>{b.free ? t('Free') : <span className="num">{money(b.price.minor, b.price.asset)}</span>}</dd>
          </div>
          <div>
            <dt>{t('New end date')}</dt>
            <dd>
              <DateText iso={newEnd} style="date" />
            </dd>
          </div>
          {wallet && !b.free && (
            <div>
              <dt>{t('Your balance')}</dt>
              <dd>
                <span className="num">{money(wallet.balance.spendable.minor || '0', wallet.balance.spendable.asset || b.price.asset)}</span>
              </dd>
            </div>
          )}
        </dl>
        {!b.free && <p className="hint">{t('The price is taken from your wallet balance.')}</p>}
        {short && (
          <Notice tone="error" action={<LinkButton to="/wallet" variant="secondary" size="sm">{t('Top up your wallet')}</LinkButton>}>
            {t('Your balance is not enough.')}
          </Notice>
        )}
      </Dialog>

      <Confirm
        open={cancelOpen}
        title={t('Turn off automatic renewal?')}
        consequence={t('The bot keeps working until {when}, then stops.', { when: when(b.expires_at, 'date') })}
        body={t('Nothing is charged after that. You can renew by hand whenever you want.')}
        confirmLabel={t('Turn off')}
        busy={busy}
        onConfirm={() => void toggleAuto(false)}
        onClose={() => setCancelOpen(false)}
      />
    </div>
  )
}

// ── version and token tab ──────────────────────────────────────────────────

function VersionsTab({ b, reload }: { b: Instance; reload: () => void }) {
  const { t } = useT()
  const [versionsOpen, setVersionsOpen] = useState(false)
  const [swapOpen, setSwapOpen] = useState(false)
  const moving = !!b.upgrade && (b.upgrade.state === 'pending' || b.upgrade.state === 'upgrading')
  return (
    <div className="bot-vers">
      <WithdrawnBanner id={b.id} />
      <Card as="section">
        <div className="bot-switch-row">
          <span className="bot-row-ico" aria-hidden><Tag /></span>
          <div>
            <h2>{t('Running version')}</h2>
            <p><bdi dir="ltr" className="mono">{b.version}</bdi>{moving && <> · {t('The update will be applied soon')}</>}</p>
          </div>
          <Button variant="secondary" size="sm" onClick={() => setVersionsOpen(true)}>{t('Change bot version')}</Button>
        </div>
        <div className="bot-switch-row">
          <span className="bot-row-ico" aria-hidden><Replace /></span>
          <div>
            <h2>{t('Replace the bot')}</h2>
            <p>{t('Switch this bot to a new Telegram bot made in BotFather. Check the notes before you confirm.')}</p>
          </div>
          {b.ready ? (
            <Button variant="secondary" size="sm" onClick={() => setSwapOpen(true)}>{t('Replace the bot')}</Button>
          ) : (
            <Button variant="secondary" size="sm" disabled disabledReason={t('The bot must be running to be replaced')}>{t('Replace the bot')}</Button>
          )}
        </div>
      </Card>
      {versionsOpen && <BotVersionsDialog id={b.id} onClose={() => { setVersionsOpen(false); reload() }} onChanged={reload} />}
      {swapOpen && <BotSwapDialog id={b.id} panel={b.panel} onClose={() => { setSwapOpen(false); reload() }} onChanged={reload} />}
    </div>
  )
}

// ── platform buttons card ──────────────────────────────────────────────────

function Platform({ b, seats }: { b: Instance; seats: number | null }) {
  const { t, tn } = useT()
  if (seats === null) return <Skeleton.List rows={2} />
  return (
    <Card as="section">
      <CardHeader title={t('Platform membership buttons')} />
      <p className="small bot-text">
        {seats > 0
          ? tn('The platform places {n} membership button in this bot’s channel lock. You cannot remove it.', 'The platform places {n} membership buttons in this bot’s channel lock. You cannot remove them.', seats, { n: n(seats) })
          : b.free
            ? t('This bot has no platform buttons.')
            : t('On a paid plan the platform adds buttons only if you allow it in the bot panel. The income is yours.')}
      </p>
      {seats > 0 && (
        <details className="side-more">
          <summary>{t('Details')}</summary>
          <ul className="items">
            {Array.from({ length: seats }, (_, i) => (
              <li key={i}>
                <span className="idx">{n(i + 1)}</span>
                {i === 0 && b.free ? <Star size={16} aria-hidden /> : <Lock size={16} aria-hidden />}
                <span>{i === 0 && b.free ? t('Main sponsor') : t('Platform button {n}', { n: n(i + 1) })}</span>
              </li>
            ))}
          </ul>
          {b.free && <p className="hint">{t('One of them is always the main sponsor: that is the price of a free plan.')}</p>}
        </details>
      )}
    </Card>
  )
}
