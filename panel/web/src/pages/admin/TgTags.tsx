import { Plus, Tag, TriangleAlert } from 'lucide-react'
import { type TgTag } from '../../api'
import { tgTags } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { EmptyState, ErrorState, LinkButton, PageHeader, Skeleton, StatusChip } from '../../ui'
import { useLive } from './shared'
import { TG_OFF } from './TgAccounts'
import { TgTabs } from './TgTagBits'
import '../../styles/pages/admin.css'
import '../../styles/pages/tg-accounts.css'

// The «Tags» tab: every tag with a one-line summary. A tag's own page is TgTag.tsx.

export function joinCounts(tag: TgTag): { failed: number; queued: number; joined: number } {
  const c = { failed: 0, queued: 0, joined: 0 }
  for (const g of tag.groups) for (const m of g.members) {
    if (m.status === 'failed') c.failed++
    else if (m.status === 'queued') c.queued++
    else c.joined++
  }
  return c
}

export function TagSummary({ tag }: { tag: TgTag }) {
  const { t } = useT()
  const p = tag.policy
  const parts: string[] = []
  if (p.write_allow.length) parts.push(t('May write to {n} destinations', { n: n(p.write_allow.length) }))
  if (p.callers.length) parts.push(t('{n} services allowed', { n: n(p.callers.length) }))
  if (tag.groups.length) parts.push(t('{n} groups', { n: n(tag.groups.length) }))
  if (p.max_new_recipients_per_day > 0) parts.push(t('{n} new recipients a day', { n: n(p.max_new_recipients_per_day) }))
  if (p.flood_wait_cap_seconds > 0) parts.push(t('Waits at most {n} seconds', { n: n(p.flood_wait_cap_seconds) }))
  return <span className="tg-sum">{parts.length ? parts.join(' · ') : t('Grants nothing yet')}</span>
}

export function AdminTgTagsPage() {
  const { t } = useT()
  const live = useLive(() => tgTags.list(), [], 30_000)
  const tags = live.data?.tags ?? []
  const create = <LinkButton to="/admin/tg-tags/new" variant="primary" icon={Plus}>{t('Create a tag')}</LinkButton>
  const head = (
    <>
      <PageHeader title={t('Telegram accounts')} lead={t('A tag is a policy written once. Every account with the tag gets it, now and later.')} action={live.data ? create : undefined} />
      <TgTabs current="tags" />
    </>
  )
  if (live.loading) return <>{head}<Skeleton.List rows={3} /></>
  if (live.error === TG_OFF)
    return (
      <>
        {head}
        <EmptyState icon={Tag} title={t('This feature is switched off')}>{t('Set TG_ACCOUNTS_OWNERS on the panel and start the tgagentd service to turn it on.')}</EmptyState>
      </>
    )
  if (live.error || !live.data) return <>{head}<ErrorState error={live.error} onRetry={live.reload} /></>
  return (
    <>
      {head}
      {tags.length === 0 ? (
        <EmptyState icon={Tag} title={t('No tag yet')} action={create}>
          {t('Give a tag the permissions once, then put it on as many accounts as you like instead of setting each account by hand.')}
        </EmptyState>
      ) : (
        <div className={'tg-listcard' + (live.refreshing ? ' is-refreshing' : '')}>
          <ul className="tga-grid tga-grid-tags" aria-label={t('Tags')}>
            {tags.map((x) => {
              const c = joinCounts(x)
              return (
                <li key={x.id} className="tga-card">
                  <div className="tga-top">
                    <span className="tga-avatar is-tag" aria-hidden><Tag /></span>
                    <a className="tga-name" href={'#/admin/tg-tags/' + x.id}>
                      <strong>{x.name}</strong>
                      <span className="tga-sub">{t('{n} accounts', { n: n(x.accounts.length) })}</span>
                    </a>
                  </div>
                  <TagSummary tag={x} />
                  {(c.failed > 0 || c.queued > 0) && (
                    <div className="tga-meta">
                      {c.failed > 0 && <StatusChip tone="danger" icon={TriangleAlert}>{t('{n} joins failed', { n: n(c.failed) })}</StatusChip>}
                      {c.queued > 0 && <StatusChip tone="warn">{t('{n} joins waiting', { n: n(c.queued) })}</StatusChip>}
                    </div>
                  )}
                </li>
              )
            })}
          </ul>
        </div>
      )}
    </>
  )
}
