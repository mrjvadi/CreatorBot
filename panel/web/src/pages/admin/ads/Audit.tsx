import { useState } from 'react'
import { Download, Search } from 'lucide-react'
import { adminPublishers, type AuditBy, type AuditEvent } from '../../../publishersApi'
import { useT } from '../../../i18n'
import { Link, n } from '../../../lib'
import { Button, Card, CopyButton, DataTable, DateText, EmptyState, ErrorState, Field, MoneyText, Select, StatusChip, TextInput, type Column, type Tone } from '../../../ui'
import { adsCall, useHashQuery } from '../shared'
import { downloadCsv } from '../moneyCsv'
import { AdsLayout } from './Layout'
import { usePaged } from './pubParts'

// «ریز جزئیات»: the append-only log of one campaign, chat or user, newest
// first, every step with its money and wallet key. Exported as CSV from the
// pages on screen.

const KINDS: { id: string; tone: Tone; text: string }[] = [
  { id: 'post', tone: 'info', text: 'Post' },
  { id: 'unpost', tone: 'neutral', text: 'Post removed' },
  { id: 'ask', tone: 'neutral', text: 'Owner asked' },
  { id: 'answer', tone: 'neutral', text: 'Owner answered' },
  { id: 'link', tone: 'neutral', text: 'Link made' },
  { id: 'join', tone: 'ok', text: 'Join' },
  { id: 'leave', tone: 'warn', text: 'Leave' },
  { id: 'stay_tier', tone: 'info', text: 'Stay tier' },
  { id: 'tier_reached', tone: 'info', text: 'Tier reached' },
  { id: 'payout', tone: 'ok', text: 'Payout' },
  { id: 'hold', tone: 'warn', text: 'Held' },
  { id: 'void', tone: 'danger', text: 'Voided' },
  { id: 'ban', tone: 'danger', text: 'Ban' },
  { id: 'unban', tone: 'ok', text: 'Ban lifted' },
  { id: 'review', tone: 'info', text: 'Review' },
  { id: 'rate_change', tone: 'info', text: 'Rate change' },
  { id: 'score', tone: 'neutral', text: 'Score' },
  { id: 'platform_buttons', tone: 'info', text: 'Platform buttons setting' },
]
const KIND = new Map(KINDS.map((k) => [k.id, k]))
const BYS: AuditBy[] = ['campaign', 'chat', 'user']

export function AdsAuditPage() {
  const { t } = useT()
  const [qs, setQs] = useHashQuery()
  const by = (BYS.find((b) => b === qs.get('by')) ?? 'chat') as AuditBy
  const id = Number(qs.get('id')) || 0
  const kinds = (qs.get('kinds') ?? '').split(',').filter(Boolean)
  const from = qs.get('from') ?? ''
  const to = qs.get('to') ?? ''
  const [draft, setDraft] = useState(id ? String(id) : '')
  const lead = t('Every step of one campaign, chat or user: posts, joins, payouts, holds, bans.')

  // a date is a Tehran-agnostic UTC day; «to» is inclusive
  const iso = (d: string, end = false) => (d ? new Date(d + (end ? 'T23:59:59Z' : 'T00:00:00Z')).toISOString() : undefined)
  const log = usePaged(
    (cursor) => (id ? adsCall(adminPublishers.audit({ by, id, kinds, from: iso(from), to: iso(to, true), cursor, limit: 100 })) : Promise.resolve({ items: [] as AuditEvent[] })),
    [by, id, kinds.join(','), from, to],
  )
  const toggle = (k: string) => setQs({ kinds: (kinds.includes(k) ? kinds.filter((x) => x !== k) : [...kinds, k]).join(',') || null })

  const columns: Column<AuditEvent>[] = [
    { key: 'at', header: t('Time'), primary: true, nowrap: true, cell: (e) => <DateText iso={e.at} style="datetime" /> },
    { key: 'kind', header: t('Event'), status: true, cell: (e) => { const k = KIND.get(e.kind); return <StatusChip tone={k?.tone ?? 'neutral'}>{k ? t(k.text) : e.kind}</StatusChip> } },
    { key: 'actor', header: t('By'), cell: (e) => <span className="muted ltr" dir="ltr">{e.actor}</span> },
    {
      key: 'refs',
      header: t('Related'),
      cell: (e) => (
        <span className="pub-refs">
          {!!e.campaign && by !== 'campaign' && <Link to={'/admin/ads/audit?by=campaign&id=' + e.campaign}>{t('Campaign {id}', { id: n(e.campaign) })}</Link>}
          {!!e.chat && by !== 'chat' && <Link to={'/admin/ads/audit?by=chat&id=' + e.chat}>{t('Chat')} <bdi dir="ltr">{e.chat}</bdi></Link>}
          {!!e.user && by !== 'user' && <Link to={'/admin/ads/verify?user=' + e.user}>{t('User')} <bdi dir="ltr">{e.user}</bdi></Link>}
          {e.source && <Link to={'/admin/ads/verify?source=' + encodeURIComponent(e.source)}><bdi dir="ltr">{e.source}</bdi></Link>}
        </span>
      ),
    },
    { key: 'amount', header: t('Amount'), align: 'end', nowrap: true, cell: (e) => (e.amount ? <MoneyText minor={e.amount.minor} asset={e.amount.asset} /> : '—') },
    { key: 'key', header: t('Wallet key'), hideOnCard: true, cell: (e) => (e.wallet_key ? <span className="uid"><code className="ltr pub-key" dir="ltr">{e.wallet_key}</code><CopyButton value={e.wallet_key} label={t('Copy wallet key')} /></span> : '—') },
    { key: 'detail', header: t('Detail'), cell: (e) => e.detail || '—' },
  ]
  const csv = () =>
    downloadCsv(`audit-${by}-${id}`, ['id', 'time', 'kind', 'actor', 'campaign', 'chat', 'user', 'source', 'asset', 'minor', 'wallet_key', 'detail'], log.items.map((e) => [e.id, e.at, e.kind, e.actor, e.campaign, e.chat, e.user, e.source, e.amount?.asset, e.amount?.minor, e.wallet_key, e.detail]))

  return (
    <AdsLayout lead={lead}>
      <Card>
        <form className="pub-audit-form" noValidate onSubmit={(e) => { e.preventDefault(); setQs({ id: draft.trim() || null }) }}>
          <Field label={t('Look up by')}>
            <Select value={by} onChange={(e) => { setDraft(''); setQs({ by: e.target.value, id: null }) }}>
              <option value="campaign">{t('Campaign')}</option>
              <option value="chat">{t('Channel or group')}</option>
              <option value="user">{t('User')}</option>
            </Select>
          </Field>
          <Field label={by === 'campaign' ? t('Campaign number') : by === 'chat' ? t('Chat id') : t('Telegram user id')}>
            <TextInput ltr inputMode="numeric" value={draft} onChange={(e) => setDraft(e.target.value)} />
          </Field>
          <Field label={t('From')}><TextInput type="date" value={from} onChange={(e) => setQs({ from: e.target.value || null })} /></Field>
          <Field label={t('To')}><TextInput type="date" value={to} onChange={(e) => setQs({ to: e.target.value || null })} /></Field>
          <Button type="submit" icon={Search}>{t('Show')}</Button>
        </form>
        <details className="pub-kinds" open={kinds.length > 0}>
          <summary>{t('Event types')}{kinds.length > 0 && ` (${n(kinds.length)})`}</summary>
          <div className="fchips" role="group" aria-label={t('Event types')}>
            {KINDS.map((k) => (
              <button key={k.id} type="button" className="fchip" aria-pressed={kinds.includes(k.id)} onClick={() => toggle(k.id)}>{t(k.text)}</button>
            ))}
          </div>
        </details>
      </Card>
      {!id ? (
        <Card><EmptyState icon={Search} title={t('Choose what to look up')}>{t('Enter an id above to see its log.')}</EmptyState></Card>
      ) : log.error && log.items.length === 0 ? (
        <ErrorState error={log.error} onRetry={log.reload} />
      ) : (
        <div className="admin-list">
          <DataTable
            caption={t('Audit log')}
            rows={log.items}
            rowKey={(e) => String(e.id)}
            columns={columns}
            pending={log.loading && log.items.length === 0}
            rowClass={(e) => (e.kind === 'void' || e.kind === 'ban' ? 'row-warn' : undefined)}
            toolbar={
              <>
                <span className="toolbar-note muted small">{t('{n} events loaded', { n: n(log.items.length) })}</span>
                <Button variant="secondary" size="sm" icon={Download} disabled={log.items.length === 0} onClick={csv}>{t('Export CSV')}</Button>
              </>
            }
            empty={<EmptyState title={t('No events')}>{t('Nothing matches these filters.')}</EmptyState>}
            footer={log.more ? <div className="pub-more"><Button variant="secondary" size="sm" loading={log.loading} onClick={log.loadMore}>{t('Show older')}</Button></div> : undefined}
          />
        </div>
      )}
    </AdsLayout>
  )
}
