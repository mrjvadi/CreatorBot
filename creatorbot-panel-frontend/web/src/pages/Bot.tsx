import { useEffect, useState } from 'react'
import { ExternalLink, Info, Lock, RefreshCw, Star, Wrench } from 'lucide-react'
import { api, formKey, type Instance, type Wallet } from '../api'
import { useT } from '../i18n'
import { botStart, money, n, when } from '../lib'
import { Button, Confirm, CopyField, DateText, Dialog, ErrorState, LinkButton, MoneyText, Notice, PageHeader, Skeleton, StatusChip, useToast } from '../ui'
import { DomainsCard } from './Domains'
import { EarningsCard } from './Earnings'
import { HealthChip, termDays, termOf, useApiError, useBotLinks, useLive } from './customer'
import { useMe } from '../App'

export function BotPage({ id }: { id: string }) {
  const { t } = useT()
  // A starting bot is polled until it is up: the person is waiting for it.
  const [b, reload, set] = useLive(() => api.instance(id), [id], (d) => d.health === 'starting')
  if (b.state === 'loading') return <Skeleton.Page />
  if (b.state === 'error')
    return (
      <>
        <PageHeader title={t('Bot not found')} back={{ to: '/bots', label: t('My bots') }} />
        <ErrorState title={t('This bot could not be opened')} error={b.error} onRetry={reload} />
      </>
    )
  return <View b={b.data} reload={reload} set={set} />
}

function View({ b, reload, set }: { b: Instance; reload: () => void; set: (i: Instance) => void }) {
  const { t } = useT()
  const me = useMe()
  const { phase } = termOf(b)
  const name = b.title || '@' + b.username
  const links = useBotLinks()
  const creatorLink = botStart(b.id) ? links.creator(botStart(b.id)) : ''
  const banner = (() => {
    if (phase === 'expired') return <Notice tone="error" title={t('This bot has ended')}>{t('The term is over. Renew to bring it back; the panel is closed until then.')}</Notice>
    if (phase === 'grace')
      return (
        <Notice tone="warn" title={t('Renew by {when}', { when: when(b.grace_until, 'date') })}>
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
    // A renewal to a newer version queues an update. Until instances.version
    // really changes the owner is told it is coming, never that it is done.
    const up = b.upgrade
    if (up && up.state === 'upgrading') return <Notice tone="info">{t('The bot is being updated to version {v}.', { v: up.target })}</Notice>
    if (up && up.state === 'pending') return <Notice tone="info">{t('The update will be applied soon')}</Notice>
    if (up && (up.state === 'rolled_back' || up.state === 'failed') && b.plan_version !== b.version) return <Notice tone="info">{t('The bot keeps running its current version. The update did not go through and our team is looking into it.')}</Notice>
    if (b.plan_version !== b.version) return <Notice tone="info">{t('Version {v} is ready — renewing updates the bot to it.', { v: b.plan_version })}</Notice>
    return null
  })()
  return (
    <>
      <PageHeader
        back={{ to: '/bots', label: t('My bots') }}
        title={name}
        lead={
          <span className="bot-lead">
            <span className="mono">@{b.username}</span>
            <HealthChip health={b.health} />
            <span>{[b.product_title || b.product, b.plan_title].filter(Boolean).join(' · ')}</span>
          </span>
        }
        action={
          <div className="bot-act">
            {b.ready ? (
              <LinkButton href={b.panel} variant="secondary" icon={ExternalLink}>
                {t('Open the bot panel')}
              </LinkButton>
            ) : (
              <Button variant="secondary" icon={ExternalLink} disabled disabledReason={t('The panel opens once the bot is running.')}>
                {t('Open the bot panel')}
              </Button>
            )}
            {creatorLink && (
              <LinkButton href={creatorLink} external variant="secondary" icon={ExternalLink}>
                {t('In the creator bot')}
              </LinkButton>
            )}
          </div>
        }
      />
      <div aria-live="polite">{banner}</div>
      <div className="bot-layout">
        <div className="bl-over">
          <Overview b={b} set={set} />
        </div>
        <div className="bl-dom">
          <DomainsCard id={b.id} publicURL={b.public_url ?? ''} />
        </div>
        <div className="bl-side">
          <Platform b={b} />
          <Technical b={b} />
        </div>
        {me.ads && (
          <div className="bl-earn">
            <EarningsCard id={b.id} free={b.free} />
          </div>
        )}
      </div>
    </>
  )
}

function Overview({ b, set }: { b: Instance; set: (i: Instance) => void }) {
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
    <section className="card ov" aria-labelledby="ov-h">
      <h2 id="ov-h">{t('Subscription and renewal')}</h2>
      <dl className="ov-grid">
        <div>
          <dt>{t('Plan')}</dt>
          <dd>
            {b.plan_title}
            <span className="ov-sub">{b.free ? t('Free') : <>{<MoneyText minor={b.price.minor} asset={b.price.asset} />} {tn('per {days} day', 'per {days} days', total, { days: n(total) })}</>}</span>
          </dd>
        </div>
        <div>
          <dt>{t('Subscription ends')}</dt>
          <dd>
            {phase === 'none' ? t('No end date') : <DateText iso={b.expires_at} style="relative" />}
            {phase !== 'none' && (
              <span className="ov-sub">
                <DateText iso={b.expires_at} style="date" />
              </span>
            )}
          </dd>
        </div>
        <div>
          <dt>{t('Running version')}</dt>
          <dd>
            <span className="mono">{b.version}</span>
            {b.upgrade && (b.upgrade.state === 'pending' || b.upgrade.state === 'upgrading') && <span className="ov-sub">{t('The update will be applied soon')}</span>}
          </dd>
        </div>
        <div>
          <dt>{t('Created')}</dt>
          <dd>
            <DateText iso={b.created_at} style="date" />
            <span className="ov-sub">{tn('{n} renewal', '{n} renewals', b.renewals, { n: n(b.renewals) })}</span>
          </dd>
        </div>
      </dl>

      {inTerm && (
        <div className="ov-progress">
          <div className="bar-track" role="progressbar" aria-valuemin={0} aria-valuemax={total} aria-valuenow={used} aria-label={t('Term used')}>
            <div className="bar-fill" style={{ width: `${(used / total) * 100}%` }} />
          </div>
          <span className="small muted">{t('{used} of {total} days used', { used: n(used), total: n(total) })}</span>
        </div>
      )}

      <div className="ov-renew">
        {b.renewable ? (
          <>
            <Button icon={RefreshCw} onClick={() => setRenewOpen(true)} disabled={b.health === 'starting'} disabledReason={b.health === 'starting' ? t('You can renew once the bot is running.') : undefined}>
              {renewLabel}
            </Button>
            <p className="hint">{t('A {days}-day renewal and an update to version {v}.', { days: n(total), v: b.plan_version })}</p>
          </>
        ) : (
          <p className="muted">{t('This plan is not renewed.')}</p>
        )}
      </div>

      {b.renewable && (
        <div className="ov-auto">
          <div className="ov-auto-head">
            <strong>{t('Automatic renewal')}</strong>
            {b.cancelled ? <StatusChip tone="neutral">{t('Off')}</StatusChip> : <StatusChip tone="ok">{t('On')}</StatusChip>}
          </div>
          {!b.cancelled ? (
            <>
              {/* Honest until creator runs renewals itself (AUTO_RENEWAL_ENABLED); creatorbot says the same. */}
              <p>{t('Automatic renewal does not run yet. Renew by hand before the term ends.')}</p>
              {!urgent && (
                <Button variant="danger" size="sm" onClick={() => setCancelOpen(true)}>
                  {t('Turn off automatic renewal')}
                </Button>
              )}
            </>
          ) : (
            <>
              <p>{urgent ? t('Automatic renewal is off. Renew by hand to keep the bot.') : t('The bot works until the end of the paid term, then stops. You can turn this back on until then.')}</p>
              {inTerm && (
                <Button variant="secondary" size="sm" loading={busy} onClick={() => void toggleAuto(true)}>
                  {t('Turn automatic renewal back on')}
                </Button>
              )}
            </>
          )}
        </div>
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
            <dd>{b.free ? t('Free') : <MoneyText minor={b.price.minor} asset={b.price.asset} />}</dd>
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
                <MoneyText minor={wallet.balance.spendable.minor || '0'} asset={wallet.balance.spendable.asset || b.price.asset} />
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
    </section>
  )
}

function Platform({ b }: { b: Instance }) {
  const { t, tn } = useT()
  return (
    <section className="card side-card" aria-labelledby="pb-h">
      <h2 id="pb-h">{t('Platform membership buttons')}</h2>
      <p className="small">
        {b.platform_slots > 0
          ? tn('The platform places {n} membership button in this bot’s channel lock. You cannot remove it.', 'The platform places {n} membership buttons in this bot’s channel lock. You cannot remove them.', b.platform_slots, { n: n(b.platform_slots) })
          : b.free
            ? t('This bot has no platform buttons.')
            : t('On a paid plan the platform adds buttons only if you allow it in the bot panel. The income is yours.')}
      </p>
      <p className="side-status">
        <Lock aria-hidden size={16} /> {tn('{n} button active', '{n} buttons active', b.platform_slots, { n: n(b.platform_slots) })}
      </p>
      {b.platform_slots > 0 && (
        <details className="side-more">
          <summary>{t('Details')}</summary>
          <ul className="items">
            {Array.from({ length: b.platform_slots }, (_, i) => (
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
    </section>
  )
}

function Technical({ b }: { b: Instance }) {
  const { t } = useT()
  return (
    <section className="card side-card">
      <details className="side-more tech">
        <summary>
          <Wrench size={16} aria-hidden /> {t('Technical information')}
        </summary>
        <div className="stack-sm">
          <CopyField label={t('Bot ID')} value={b.id} />
          {b.server && <CopyField label={t('Server')} value={b.server} />}
          <p className="small muted">
            {t('Created')}: <DateText iso={b.created_at} style="datetime" />
          </p>
        </div>
      </details>
    </section>
  )
}

