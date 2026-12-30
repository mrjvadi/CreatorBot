import { useMe } from '../../../App'
import { can } from '../../../access'
import { useState } from 'react'
import { Check, Coins, X } from 'lucide-react'
import { api, type Settlement } from '../../../api'
import { useT } from '../../../i18n'
import { money, n } from '../../../lib'
import { Badge, Button, Confirm, DataTable, DateText, EmptyState, MoneyText, Pagination, Skeleton, StatusChip, useToast, type Column, type Tone } from '../../../ui'
import { adsCall, FilterChips, useFail, useHashQuery, useLive, UserId } from '../shared'
import { AdsLayout } from './Layout'

const PAGE = 50
const STATE: Record<Settlement['state'], { tone: Tone; label: string }> = {
  paid: { tone: 'ok', label: 'Paid' },
  pending: { tone: 'info', label: 'Pending' },
  held: { tone: 'warn', label: 'Held for review' },
  voided: { tone: 'neutral', label: 'Voided' },
}
const REASONS: Record<string, string> = {
  few_joins: 'Too little traffic to judge',
  short_stays: 'Many leave within minutes',
  low_retention: 'Most leave within a day',
  mass_join: 'Joins arrive in bursts',
  farm_users: 'Its joiners quick-leave on other bots too',
}

// «inst:pur_000…0a1b2c3d» is long; the last eight characters tell bots apart, the title has the rest.
function shortId(id: string): string {
  const b = id.replace(/^inst:/, '')
  return b.length > 14 ? '…' + b.slice(-8) : b
}

export function AdsSettlementsPage() {
  const mayDecide = can(useMe(), 'finance_decide')
  const { t, tn } = useT()
  const toast = useToast()
  const fail = useFail()
  const [qs, setQs] = useHashQuery()
  const st = qs.get('state') ?? ''
  const state = (STATE as Record<string, unknown>)[st] ? st : ''
  const page = Math.max(1, Number(qs.get('page')) || 1)
  const data = useLive(() => adsCall(api.adminAds.settlements()), [])
  const [busy, setBusy] = useState(false)
  const [voiding, setVoiding] = useState<Settlement | null>(null)
  const lead = t('Every daily payout: gross earned, the fee kept, the net paid to the renter’s wallet. A payout held for review waits here for you: release it, or void it and the advertisers get that spend back.')

  async function act(fn: () => Promise<unknown>, ok: string) {
    setBusy(true)
    try {
      await fn()
      toast('ok', ok)
      data.reload()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }

  if (data.loading)
    return (
      <AdsLayout lead={lead}>
        <Skeleton.List rows={6} />
      </AdsLayout>
    )
  if (data.error || !data.data) return <AdsLayout lead={lead} error={data.error ?? ''} onRetry={data.reload} />
  const all = data.data.items
  const heldN = all.filter((s) => s.state === 'held').length
  const rows = all.filter((s) => !state || s.state === state)
  const shown = rows.slice((page - 1) * PAGE, page * PAGE)
  const chips = [
    { id: '', label: t('All') },
    { id: 'paid', label: t('Paid') },
    { id: 'pending', label: t('Pending') },
    { id: 'held', label: t('Held'), count: heldN },
    { id: 'voided', label: t('Voided') },
  ]

  const columns: Column<Settlement>[] = [
    {
      key: 'bot',
      header: t('Bot'),
      primary: true,
      cell: (s) => (
        <span className="cell-bot">
          <code className="ltr" dir="ltr" title={s.instance}>{shortId(s.instance)}</code>
          <span className="muted small"><UserId id={s.owner} /></span>
        </span>
      ),
    },
    {
      key: 'state',
      header: t('Status'),
      status: true,
      cell: (s) => (
        <span className="cell-bot">
          <StatusChip tone={STATE[s.state].tone}>{t(STATE[s.state].label)}</StatusChip>
          {s.score > 0 && <span className="muted small">{t('trust {n}', { n: n(s.score) })}</span>}
          {s.state === 'held' && (s.reasons ?? []).length > 0 && (
            <span className="why">
              {(s.reasons ?? []).map((r) => <Badge key={r} tone="warn">{t(REASONS[r] ?? r)}</Badge>)}
            </span>
          )}
        </span>
      ),
    },
    { key: 'day', header: t('Day'), cell: (s) => <DateText iso={s.day} style="date" /> },
    { key: 'net', header: t('Net'), align: 'end', cell: (s) => <strong><MoneyText minor={s.net.minor} asset={s.net.asset} /></strong> },
    { key: 'members', header: t('Members'), align: 'end', cell: (s) => <span className="num">{n(s.members)}</span> },
    { key: 'gross', header: t('Gross'), align: 'end', hideOnCard: true, cell: (s) => <MoneyText minor={s.gross.minor} asset={s.gross.asset} /> },
    { key: 'fee', header: t('Fee'), align: 'end', hideOnCard: true, cell: (s) => <MoneyText minor={s.fee.minor} asset={s.fee.asset} /> },
  ]

  return (
    <AdsLayout lead={lead}>
      <div className="admin-list admin-actions-below">
        <DataTable
          caption={t('Payouts')}
          rows={shown}
          rowKey={(s) => String(s.id)}
          columns={columns}
          rowClass={(s) => (s.state === 'held' ? 'row-warn' : undefined)}
          toolbar={
            <>
              <FilterChips label={t('Filter payouts')} items={chips} value={state} onChange={(id) => setQs({ state: id || null, page: null })} />
              <span className="toolbar-count muted small" role="status" aria-live="polite">{tn('{n} payout', '{n} payouts', rows.length, { n: n(rows.length) })}</span>
            </>
          }
          empty={
            all.length === 0 ? (
              <EmptyState icon={Coins} title={t('Nothing paid yet.')} />
            ) : (
              <EmptyState icon={Coins} title={t('No results')} action={<Button variant="secondary" onClick={() => setQs({ state: null, page: null })}>{t('Clear filters')}</Button>} />
            )
          }
          actions={!mayDecide ? undefined : (s) =>
            s.state === 'held' ? (
              <span className="tp-actions">
                <Button size="sm" icon={Check} disabled={busy} onClick={() => void act(() => api.adminAds.release(s.id), t('Released and paid'))}>{t('Release')}</Button>
                <Button size="sm" variant="danger" icon={X} disabled={busy} onClick={() => setVoiding(s)}>{t('Void')}</Button>
              </span>
            ) : null
          }
          footer={<Pagination page={page} pageSize={PAGE} total={rows.length} onPage={(p) => setQs({ page: p > 1 ? String(p) : null })} />}
        />
      </div>
      <Confirm
        open={!!voiding}
        title={t('Void this payout?')}
        body={voiding ? t('The renter of {bot} is not paid for {day}; the advertisers’ budgets get {gross} back. Those stays never earn again.', { bot: voiding.instance, day: voiding.day, gross: money(voiding.gross.minor, voiding.gross.asset) }) : ''}
        confirmLabel={t('Void')}
        busy={busy}
        onConfirm={() => {
          const s = voiding
          setVoiding(null)
          if (s) void act(() => api.adminAds.void(s.id), t('Voided'))
        }}
        onClose={() => setVoiding(null)}
      />
    </AdsLayout>
  )
}
