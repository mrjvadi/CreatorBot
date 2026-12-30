import { latinDigits, searchKey } from '../lib-search'
import { useEffect, useMemo, useState } from 'react'
import { Bot as BotIcon, Copy, ExternalLink, LayoutGrid, List, Plus, Search, Send } from 'lucide-react'
import { api, type Instance } from '../api'
import { Progress } from '../chart'
import { useT } from '../i18n'
import { Link, n, when } from '../lib'
import { Badge, Button, DataTable, EmptyState, ErrorState, LinkButton, PageHeader, useToast, type Column } from '../ui'
import { HealthChip, RowMenu, TermLine, termDays, termOf, useLive, type RowMenuItem } from './customer'

// "My bots": a launchpad. The name opens the bot's page; the one primary
// action on a card is «باز کردن پنل»; «⋯» holds the rest. Filters are ONE
// segmented control with counts.

type Filter = 'all' | 'ok' | 'attention' | 'ending'
type View = 'cards' | 'table'

export function needsAttention(b: Instance): boolean {
  const p = termOf(b).phase
  return b.health === 'unhealthy' || b.health === 'stopped' || b.health === 'unknown' || p === 'grace' || p === 'expired'
}
function isOk(b: Instance): boolean {
  return b.health === 'healthy' && !needsAttention(b)
}
function ending(b: Instance): boolean {
  return termOf(b).phase === 'soon'
}
function botQuery() {
  const values = new URLSearchParams(window.location.hash.split('?')[1])
  const filter = values.get('filter')
  return { query: values.get('q') ?? '', filter: filter === 'ok' || filter === 'attention' || filter === 'ending' ? filter : 'all' } as const
}
const VIEW_KEY = 'panel.bots.view'
function savedView(): View {
  try {
    return localStorage.getItem(VIEW_KEY) === 'table' ? 'table' : 'cards'
  } catch {
    return 'cards'
  }
}

export function BotsPage() {
  const { t, tn } = useT()
  const [list, reload] = useLive(() => api.instances(), [], (d) => d.items.some((b) => b.health === 'starting'))
  const [filter, setFilter] = useState<Filter>(() => botQuery().filter)
  const [shown, setShown] = useState(12)
  const [query, setQuery] = useState(() => botQuery().query)
  const [view, setView] = useState<View>(savedView)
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
  const chooseView = (v: View) => {
    setView(v)
    try {
      localStorage.setItem(VIEW_KEY, v)
    } catch {
      /* private mode: the choice just is not remembered */
    }
  }
  const items = useMemo(() => {
    if (list.state !== 'ok') return []
    const rank = (b: Instance) => (b.health === 'unhealthy' ? 0 : needsAttention(b) ? 1 : 2)
    return [...list.data.items].sort((a, b) => rank(a) - rank(b))
  }, [list])
  const term = searchKey(query)
  const visible = items.filter((b) => {
    const matchesText = !term || [b.title, b.username, b.product_title, b.product, b.plan_title].some((value) => searchKey(value).includes(term))
    const matchesFilter = filter === 'all' || (filter === 'ok' && isOk(b)) || (filter === 'attention' && needsAttention(b)) || (filter === 'ending' && ending(b))
    return matchesText && matchesFilter
  })
  const segments: { id: Filter; label: string; count: number }[] = [
    { id: 'all', label: t('All'), count: items.length },
    { id: 'ok', label: t('Healthy'), count: items.filter(isOk).length },
    { id: 'attention', label: t('Needs attention'), count: items.filter(needsAttention).length },
    { id: 'ending', label: t('Ending soon'), count: items.filter(ending).length },
  ]
  const filterBots = (next: Filter) => {
    setFilter(next)
    setShown(12)
  }

  const header = (
    <PageHeader
      title={t('My bots')}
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
        <div className="bots-grid" aria-busy="true" aria-label={t('Loading')}>
          {[0, 1, 2].map((i) => (
            <div key={i} className="bot-card bot-skel" aria-hidden>
              <div className="bot-top">
                <span className="skeleton sk-ico" />
                <span className="sk-lines">
                  <span className="skeleton sk-l1" />
                  <span className="skeleton sk-l2" />
                </span>
              </div>
              <span className="skeleton sk-l3" />
              <span className="skeleton sk-btn" />
            </div>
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
  const sliced = visible.slice(0, shown)
  return (
    <>
      {header}
      {items.length === 0 ? (
        <EmptyState icon={BotIcon} title={t('You have no bots yet')} action={<LinkButton to="/new" icon={Plus}>{t('Create your first bot')}</LinkButton>}>
          {t('Make one in a few minutes: pick a bot, paste its token from @BotFather, and you are done.')}
        </EmptyState>
      ) : (
        <section className="bots-sec" aria-label={t('My bots')}>
          <div className="bots-bar">
            <div className="bots-seg" role="group" aria-label={t('Filter bots')}>
              {segments.map((s) => (
                <button key={s.id} type="button" aria-pressed={filter === s.id} onClick={() => filterBots(s.id)}>
                  {s.label}
                  <span className="bots-seg-n">{n(s.count)}</span>
                </button>
              ))}
            </div>
            <label className="bots-search">
              <Search aria-hidden />
              <input type="search" value={query} placeholder={t('Search bots by name or username')} aria-label={t('Search bots by name or username')} onChange={(event) => {
                setQuery(event.target.value)
                setShown(12)
              }} />
            </label>
            <div className="seg bots-view" role="group" aria-label={t('View')}>
              <button type="button" aria-pressed={view === 'cards'} onClick={() => chooseView('cards')} title={t('Cards')}>
                <LayoutGrid aria-hidden />
                <span>{t('Cards')}</span>
              </button>
              <button type="button" aria-pressed={view === 'table'} onClick={() => chooseView('table')} title={t('Table')}>
                <List aria-hidden />
                <span>{t('Table')}</span>
              </button>
            </div>
          </div>
          <p className="bots-count muted small" role="status">{tn('{n} bot', '{n} bots', visible.length, { n: n(visible.length) })}</p>
          {visible.length === 0 ? (
            <EmptyState icon={Search} title={t('No bots match this filter.')} action={<Button variant="secondary" onClick={() => { setQuery(''); filterBots('all') }}>{t('Clear filters')}</Button>} />
          ) : view === 'cards' ? (
            <div className="bots-grid">
              {sliced.map((b) => <BotCard key={b.id} b={b} />)}
            </div>
          ) : (
            <BotsTable rows={sliced} />
          )}
          {visible.length > shown && (
            <div className="bots-more">
              <Button variant="secondary" onClick={() => setShown((s) => s + 12)}>{t('Show more')}</Button>
            </div>
          )}
        </section>
      )}
    </>
  )
}

function useBotMenu() {
  const { t } = useT()
  const toast = useToast()
  return (b: Instance): RowMenuItem[] => [
    { key: 'details', label: t('Bot details'), icon: BotIcon, to: `/bots/${encodeURIComponent(b.id)}` },
    {
      key: 'copy',
      label: t('Copy username'),
      icon: Copy,
      onSelect: () => {
        navigator.clipboard?.writeText('@' + b.username).then(() => toast('ok', t('Copied')), () => undefined)
      },
    },
    { key: 'tg', label: t('Open in Telegram'), icon: Send, href: `https://t.me/${b.username}` },
  ]
}

function Handle({ b }: { b: Instance }) {
  return <bdi dir="ltr" className="bot-handle">@{b.username}</bdi>
}

function BotTags({ b }: { b: Instance }) {
  const { t } = useT()
  const pending = b.upgrade && (b.upgrade.state === 'pending' || b.upgrade.state === 'upgrading')
  return (
    <>
      {b.free && <Badge tone="neutral">{t('Free')}</Badge>}
      {b.package && <Badge tone="info">{t('In a package')}</Badge>}
      {pending
        ? <Badge tone="info">{t('The update will be applied soon')}</Badge>
        : b.plan_version !== b.version && <Badge tone="info">{t('Version {v} is ready', { v: b.plan_version })}</Badge>}
    </>
  )
}

// TermBar: remaining days as a bar while the term runs; a chip otherwise.
function TermBar({ b }: { b: Instance }) {
  const { t } = useT()
  const { phase, days } = termOf(b)
  if (phase !== 'ok' && phase !== 'soon') return <TermLine b={b} />
  const total = termDays(b)
  const text = t(phase === 'soon' && !b.cancelled ? '{n} days left — renew' : '{n} days left', { n: n(days) })
  return (
    <div className="bot-termbar">
      <Progress size="sm" tone={phase === 'soon' ? 'warn' : 'accent'} value={Math.min(days, total)} max={total} ariaLabel={text} label={<span className="small">{text}</span>} />
      {phase === 'ok' && <span className="muted small">{t(b.cancelled ? 'Ends {when}' : 'Renews {when}', { when: when(b.expires_at, 'relative') })}</span>}
    </div>
  )
}

export function BotCard({ b }: { b: Instance }) {
  const { t } = useT()
  const menu = useBotMenu()
  const name = b.title || '@' + b.username
  const product = [b.product_title || b.product, latinDigits(b.plan_title ?? '')].filter(Boolean).join(' · ')
  const tone = b.health === 'unhealthy' || b.health === 'stopped' ? 'bad' : b.health === 'healthy' ? 'good' : 'idle'
  return (
    <article className={'bot-card ' + tone}>
      <div className="bot-top">
        <span className="bot-ico"><BotIcon aria-hidden /></span>
        <div className="bot-id">
          <h3>
            <Link to={`/bots/${encodeURIComponent(b.id)}`} className="bot-link" title={t('Open {name}', { name })}>
              {name}
              <span className="sr"> — {t('Open {name}', { name })}</span>
            </Link>
          </h3>
          <Handle b={b} />
        </div>
        <HealthChip health={b.health} />
      </div>
      <div className="bot-plan">
        <span className="bot-product">{product}</span>
        <BotTags b={b} />
      </div>
      <div className="bot-term">
        <TermBar b={b} />
      </div>
      <div className="bot-foot">
        {b.ready ? (
          <LinkButton href={b.panel} variant="primary" icon={ExternalLink} className="bot-panel">
            {t('Open panel')}
          </LinkButton>
        ) : (
          <span className="muted small bot-wait">{t('The panel opens once the bot is running.')}</span>
        )}
        <RowMenu items={menu(b)} label={t('More actions')} />
      </div>
    </article>
  )
}

function BotsTable({ rows }: { rows: Instance[] }) {
  const { t } = useT()
  const menu = useBotMenu()
  const columns: Column<Instance>[] = [
    {
      key: 'bot',
      header: t('Bot'),
      primary: true,
      cell: (b) => (
        <span className="bt-bot">
          <span className="bot-ico sm"><BotIcon aria-hidden /></span>
          <span className="bt-id">
            <strong>{b.title || '@' + b.username}</strong>
            <Handle b={b} />
          </span>
        </span>
      ),
    },
    { key: 'product', header: t('Product'), cell: (b) => <span className="bt-prod">{[b.product_title || b.product, latinDigits(b.plan_title ?? '')].filter(Boolean).join(' · ')} <BotTags b={b} /></span> },
    { key: 'term', header: t('Term'), cell: (b) => <TermBar b={b} /> },
    { key: 'health', header: t('Status'), status: true, cell: (b) => <HealthChip health={b.health} /> },
  ]
  return (
    <DataTable
      columns={columns}
      rows={rows}
      rowKey={(b) => b.id}
      caption={t('My bots')}
      href={(b) => `/bots/${encodeURIComponent(b.id)}`}
      actions={(b) => (
        <span className="bt-actions">
          {b.ready && (
            <LinkButton href={b.panel} variant="secondary" size="sm" icon={ExternalLink}>
              {t('Open panel')}
            </LinkButton>
          )}
          <RowMenu items={menu(b)} label={t('More actions')} />
        </span>
      )}
    />
  )
}

