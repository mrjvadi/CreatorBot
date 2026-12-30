import { useEffect, useMemo, useState } from 'react'
import { Activity, Bot as BotIcon, Clock3, ExternalLink, Plus, Search, TriangleAlert } from 'lucide-react'
import { api, type Instance } from '../api'
import { useT } from '../i18n'
import { Link, n } from '../lib'
import { Badge, Button, EmptyState, ErrorState, LinkButton, PageHeader } from '../ui'
import { FilterChips, HealthChip, TermLine, termOf, useLive } from './customer'

// "My bots": a launchpad, not a table. The whole card opens the bot; the one
// primary action on the page is «ربات جدید».

type Filter = 'all' | 'ok' | 'attention' | 'ending'

function needsAttention(b: Instance): boolean {
  const p = termOf(b).phase
  return b.health === 'unhealthy' || b.health === 'stopped' || b.health === 'unknown' || p === 'grace' || p === 'expired'
}
function botQuery() {
  const values = new URLSearchParams(window.location.hash.split('?')[1])
  const filter = values.get('filter')
  return { query: values.get('q') ?? '', filter: filter === 'ok' || filter === 'attention' || filter === 'ending' ? filter : 'all' } as const
}
function ending(b: Instance): boolean {
  return termOf(b).phase === 'soon'
}

export function BotsPage() {
  const { t, tn } = useT()
  const [list, reload] = useLive(() => api.instances(), [], (d) => d.items.some((b) => b.health === 'starting'))
  const [filter, setFilter] = useState<Filter>(() => botQuery().filter)
  const [shown, setShown] = useState(12)
  const [query, setQuery] = useState(() => botQuery().query)
  useEffect(() => {
    const sync = () => {
      const current = botQuery()
      setQuery(current.query)
      setFilter(current.filter)
      setShown(12)
    }
    window.addEventListener('hashchange', sync)
    return () => window.removeEventListener('hashchange', sync)
  }, [])
  const items = useMemo(() => {
    if (list.state !== 'ok') return []
    const rank = (b: Instance) => (b.health === 'unhealthy' ? 0 : needsAttention(b) ? 1 : 2)
    return [...list.data.items].sort((a, b) => rank(a) - rank(b))
  }, [list])
  const term = query.trim().replace(/^@/, '').toLocaleLowerCase()
  const visible = items.filter((b) => {
    const matchesText = !term || [b.title, b.username, b.product_title, b.product].some((value) => value?.toLocaleLowerCase().includes(term))
    const matchesFilter = filter === 'all' || (filter === 'ok' && b.health === 'healthy' && !needsAttention(b)) || (filter === 'attention' && needsAttention(b)) || (filter === 'ending' && ending(b))
    return matchesText && matchesFilter
  })
  const metrics = [
    { label: t('My bots'), value: items.length, icon: BotIcon, tone: 'indigo', filter: 'all' },
    { label: t('Healthy'), value: items.filter((b) => b.health === 'healthy' && !needsAttention(b)).length, icon: Activity, tone: 'green', filter: 'ok' },
    { label: t('Needs attention'), value: items.filter(needsAttention).length, icon: TriangleAlert, tone: 'amber', filter: 'attention' },
    { label: t('Ending soon'), value: items.filter(ending).length, icon: Clock3, tone: 'sky', filter: 'ending' },
  ] as const
  const filterBots = (next: Filter) => {
    setFilter(next)
    setShown(12)
  }


  const header = (
    <PageHeader
      title={t('Bot dashboard')}
      lead={t('Manage the bots you have rented from here.')}
      action={
        <LinkButton to="/new" icon={Plus}>
          {t('New bot')}
        </LinkButton>
      }
    />
  )
  if (list.state === 'loading')
    return (
      <>
        {header}
        <div className="bots-grid" aria-busy="true">
          {[0, 1, 2].map((i) => (
            <div key={i} className="skeleton bot-skel" />
          ))}
        </div>
      </>
    )
  if (list.state === 'error')
    return (
      <>
        {header}
        <ErrorState title={t('The bots could not be loaded')} error={list.error} onRetry={reload} />
      </>
    )
  return (
    <>
      {header}
      <section className="cloud-kpis" aria-label={t('Bot status')}>
        {metrics.map(({ label, value, icon: Icon, tone, filter: target }) => (
          <button type="button" key={target} className={'cloud-kpi cloud-' + tone} aria-pressed={filter === target} onClick={() => filterBots(target)}>
            <span className="cloud-kpi-icon"><Icon size={20} aria-hidden /></span>
            <span className="cloud-kpi-label">{label}</span>
            <strong>{n(value)}</strong>
          </button>
        ))}
      </section>
      <section className="cloud-bots" aria-labelledby="cloud-bots-heading">
        <div className="cloud-bots-head">
          <h2 id="cloud-bots-heading">{t('My bots')}</h2>
          {items.length > 0 && (
            <label className="cloud-search">
              <Search size={18} aria-hidden />
              <input type="search" value={query} placeholder={t('Search bots by name or username')} aria-label={t('Search bots by name or username')} onChange={(event) => {
                setQuery(event.target.value)
                setShown(12)
              }} />
            </label>
          )}
        </div>
        {items.length === 0 ? (
          <EmptyState icon={BotIcon} title={t('You have no bots yet')} action={<LinkButton to="/new" icon={Plus}>{t('Create your first bot')}</LinkButton>}>
            {t('Make one in a few minutes: pick a bot, paste its token from @BotFather, and you are done.')}
          </EmptyState>
        ) : (
          <>
            <div className="cloud-bots-filters">
              <FilterChips label={t('Filter bots')} value={filter} onChange={filterBots} items={metrics.map((metric) => ({ id: metric.filter, label: metric.filter === 'all' ? t('All') : metric.label }))} />
              <span className="muted small" role="status">{tn('{n} bot', '{n} bots', visible.length, { n: n(visible.length) })}</span>
            </div>
            {visible.length === 0 ? (
              <EmptyState icon={Search} title={t('No bots match this filter.')} action={<Button variant="secondary" onClick={() => { setQuery(''); filterBots('all') }}>{t('Clear filters')}</Button>} />
            ) : (
              <div className="bots-grid">
                {visible.slice(0, shown).map((b) => <BotCard key={b.id} b={b} />)}
              </div>
            )}
            {visible.length > shown && (
              <div className="bots-more">
                <Button variant="secondary" onClick={() => setShown((s) => s + 12)}>{t('Show more')}</Button>
              </div>
            )}
          </>
        )}
      </section>
    </>
  )
}

export function BotCard({ b }: { b: Instance }) {
  const { t } = useT()
  const name = b.title || '@' + b.username
  return (
    <article className={'bot-card' + (b.health === 'unhealthy' ? ' bad' : '')}>
      <div className="bot-top">
        <span className="avatar">
          <BotIcon size={20} aria-hidden />
        </span>
        <div className="bot-id">
          <h3>
            <Link to={`/bots/${encodeURIComponent(b.id)}`} className="bot-link" title={t('Open {name}', { name })}>
              {name}
              <span className="sr"> — {t('Open {name}', { name })}</span>
            </Link>
          </h3>
          <span className="mono bot-handle">@{b.username}</span>
        </div>
        <HealthChip health={b.health} />
      </div>
      <p className="bot-plan">
        {[b.product_title || b.product, b.plan_title].filter(Boolean).join(' · ')}
        {b.free && <Badge tone="neutral">{t('Free')}</Badge>}
        {b.upgrade && (b.upgrade.state === 'pending' || b.upgrade.state === 'upgrading')
          ? <Badge tone="info">{t('The update will be applied soon')}</Badge>
          : b.plan_version !== b.version && <Badge tone="info">{t('Version {v} is ready', { v: b.plan_version })}</Badge>}
      </p>
      <div className="bot-term">
        <TermLine b={b} />
      </div>
      <div className="bot-foot">
        {b.ready ? (
          <LinkButton href={b.panel} variant="secondary" icon={ExternalLink} className="bot-panel">
            {t('Open the bot panel')}
          </LinkButton>
        ) : (
          <span className="muted small">{t('The panel opens once the bot is running.')}</span>
        )}
      </div>
    </article>
  )
}
