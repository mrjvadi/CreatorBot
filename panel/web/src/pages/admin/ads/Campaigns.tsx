import { useEffect, useRef, useState } from 'react'
import { Check, Bot, Megaphone, Pause, Pencil, Play, Plus, Star, Trash2, X } from 'lucide-react'
import { api, type Campaign, type CampaignState } from '../../../api'
import { useT } from '../../../i18n'
import { money, n, toMinor } from '../../../lib'
import { Button, Card, CardHeader, Confirm, Dialog, CopyButton, DataTable, EmptyState, Field, Prompt, Skeleton, StatusChip, Switch, TextInput, useToast, type Column, type Tone } from '../../../ui'
import { ActionMenu, adsCall, FilterChips, Meter, useFail, useHashQuery, useLive } from '../shared'
import { AdsLayout } from './Layout'
import { KindChip, kindOf, CampaignPrice, hasBudget } from '../../CampaignKind'
import { MemberBotsPanel, ReadinessChip, wantsReadiness } from '../../MemberBots'
import { GapNotice, LinkStateChip } from '../../LinkSource'

const STATE: Record<CampaignState, { tone: Tone; label: string }> = {
  pending: { tone: 'warn', label: 'Waiting for approval' },
  active: { tone: 'ok', label: 'Active' },
  paused: { tone: 'neutral', label: 'Paused' },
  rejected: { tone: 'danger', label: 'Rejected' },
  exhausted: { tone: 'neutral', label: 'Budget used up' },
  deleted: { tone: 'neutral', label: 'Ended' },
}
const empty: Partial<Campaign> = { chat_id: 0, title: '', main: false, state: 'active' }

export function AdsCampaignsPage() {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const [qs, setQs] = useHashQuery()
  const filter = qs.get('filter') ?? ''
  const data = useLive(() => Promise.all([adsCall(api.adminAds.campaigns()), adsCall(api.adminAds.settings())]), [])
  const [edit, setEdit] = useState<Partial<Campaign> | null>(null)
  const [price, setPrice] = useState('')
  const [errs, setErrs] = useState<Record<string, string>>({})
  const [busy, setBusy] = useState(false)
  const [reject, setReject] = useState<Campaign | null>(null)
  const [remove, setRemove] = useState<Campaign | null>(null)
  const [bots, setBots] = useState<Campaign | null>(null)
  const panel = useRef<HTMLFormElement>(null)
  const lead = t('The channels the platform sends members into: its own sponsors, and advertisers’ campaigns — proposed in the ads bot or on the Advertise page, approved here, paid from their budgets.')

  useEffect(() => {
    if (edit) panel.current?.scrollIntoView({ block: 'nearest' })
  }, [edit])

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
  const open = (c: Partial<Campaign>) => {
    setEdit({ ...c })
    setErrs({})
    setPrice(c.price_per_100 ? String(c.price_per_100.minor / 1e9) : '')
  }
  async function save(asset: string) {
    if (!edit) return
    const e: Record<string, string> = {}
    if (!edit.title?.trim()) e.title = t('This field is required')
    if (!edit.chat_id) e.chat = t('Enter the channel id, for example -1001234567890')
    const minor = toMinor(price)
    if (minor === null && price.trim() !== '0') e.price = t('Enter a positive amount with at most 9 decimals.')
    setErrs(e)
    if (Object.keys(e).length) return
    setBusy(true)
    try {
      await api.adminAds.saveCampaign({ ...edit, kind: 'join', price_per_100: { asset, minor: minor ?? 0 } })
      toast('ok', t('Saved'))
      setEdit(null)
      data.reload()
    } catch (x) {
      fail(x)
    } finally {
      setBusy(false)
    }
  }

  if (data.loading)
    return (
      <AdsLayout lead={lead}>
        <Skeleton.List rows={5} />
      </AdsLayout>
    )
  if (data.error || !data.data) return <AdsLayout lead={lead} error={data.error ?? ''} onRetry={data.reload} />
  const [list, settings] = data.data
  const asset = settings.asset
  const pendingN = list.items.filter((c) => c.state === 'pending').length
  const rows = list.items.filter((c) => (filter === 'pending' ? c.state === 'pending' : filter === 'active' ? c.state === 'active' : filter === 'paused' ? c.state === 'paused' : true))
  const chips = [
    { id: '', label: t('All') },
    { id: 'pending', label: t('Waiting for approval'), count: pendingN },
    { id: 'active', label: t('Active') },
    { id: 'paused', label: t('Paused') },
  ]
  const left = (c: Campaign) => Math.max(0, Number(c.budget.minor) - Number(c.spent.minor) - Number(c.refunded.minor))

  const columns: Column<Campaign>[] = [
    {
      key: 'title',
      header: t('Campaign'),
      primary: true,
      cell: (c) => (
        <span className="cell-bot">
          <span>
            {c.main && <Star size={14} aria-hidden className="star" />} {c.title}
          </span>
          <span className="muted small">{c.advertiser ? t('by {who}', { who: c.advertiser }) : c.main ? t('Main sponsor') : t('Own sponsor')}</span>
          <KindChip kind={kindOf(c)} />
        </span>
      ),
    },
    {
      key: 'state',
      header: t('Status'),
      status: true,
      cell: (c) => (
        <span className="cell-bot">
          <StatusChip tone={STATE[c.state].tone}>{t(STATE[c.state].label)}</StatusChip>
          {kindOf(c) === 'join' && wantsReadiness(c.state) &&
            (c.readiness === 'covered' ? (
              <ReadinessChip state={c.readiness} />
            ) : (
              <button type="button" className="mb-chip-btn" title={t('Member bots')} onClick={() => setBots(c)}>
                <ReadinessChip state={c.readiness} />
              </button>
            ))}
          {wantsReadiness(c.state) && <LinkStateChip state={c.link_state} />}
          <GapNotice gap={c.gap} />
        </span>
      ),
    },
    {
      key: 'chat',
      header: t('Channel'),
      cell: (c) => (
        <span className="uid">
          <code className="ltr" dir="ltr">{c.chat_id}</code>
          <CopyButton value={String(c.chat_id)} label={t('Copy channel id')} />
        </span>
      ),
    },
    { key: 'price', header: t('Per 100'), align: 'end', cell: (c) => <CampaignPrice price={c.price_per_100} /> },
    {
      key: 'budget',
      header: t('Budget'),
      cell: (c) =>
        c.advertiser && !hasBudget(c) ? t('Unavailable') : c.advertiser ? (
          <div className="srv-cap">
            <span>{t('{spent} of {budget} spent', { spent: money(c.spent.minor, c.spent.asset), budget: money(c.budget.minor, c.budget.asset) })}</span>
            <Meter value={Number(c.spent.minor)} max={Number(c.budget.minor)} label={t('Budget of {name}', { name: c.title })} />
            <span className="muted small">{t('left {left}', { left: money(left(c), c.budget.asset) })}</span>
          </div>
        ) : (
          <span className="muted">—</span>
        ),
    },
    { key: 'members', header: t('Results'), cell: (c) => <span className="mb-nowrap">{kindOf(c) === 'view' ? t('{views} unique views', { views: n(c.views ?? 0) }) : t('{joined} joined · {inside} inside', { joined: n(c.joined ?? 0), inside: n(c.members ?? 0) })}</span> },
  ]

  return (
    <AdsLayout lead={lead} action={<Button icon={Plus} onClick={() => open(empty)}>{t('New sponsor')}</Button>}>
      {edit && (
        <form
          ref={panel}
          className="card ads-panel"
          onSubmit={(e) => {
            e.preventDefault()
            void save(asset)
          }}
          noValidate
        >
          <CardHeader title={edit.id ? t('Edit sponsor') : t('New sponsor')} />
          <div className="field-row">
            <Field label={t('Title')} error={errs.title} required>
              <TextInput autoFocus value={edit.title ?? ''} onChange={(e) => setEdit({ ...edit, title: e.target.value })} />
            </Field>
            <Field label={t('Channel id')} hint={t('e.g. -1001234567890; the member-bot must be an admin there')} error={errs.chat} required>
              <TextInput ltr inputMode="numeric" value={edit.chat_id ? String(edit.chat_id) : ''} onChange={(e) => setEdit({ ...edit, chat_id: Number(e.target.value.replace(/[^-\d]/g, '')) || 0 })} />
            </Field>
          </div>
          <p className="muted small">{t('The member bot makes the join link itself; only someone who joins through it is counted.')}</p>
          <div className="field-row">
            <Field label={t('Price per 100 members ({asset})', { asset })} hint={toMinor(price) !== null && price.trim() !== '' ? t('Equals {amount} per 100 members who stay the full term', { amount: money(toMinor(price) ?? 0, asset) }) : t('e.g. 2000')} error={errs.price} required>
              <TextInput ltr inputMode="decimal" value={price} onChange={(e) => setPrice(e.target.value)} />
            </Field>
          </div>
          <Switch checked={!!edit.main} onChange={(v) => setEdit({ ...edit, main: v })} label={t('Main sponsor')} hint={t('The button every free bot carries. One at a time.')} />
          <Switch checked={edit.state !== 'paused'} onChange={(v) => setEdit({ ...edit, state: v ? 'active' : 'paused' })} label={t('Active')} hint={t('Off means it is placed on no bot.')} />
          <div className="actions">
            <Button variant="secondary" onClick={() => setEdit(null)} disabled={busy}>{t('Cancel')}</Button>
            <Button type="submit" loading={busy}>{t('Save')}</Button>
          </div>
        </form>
      )}
      {list.items.length === 0 && !edit ? (
        <Card>
          <EmptyState icon={Megaphone} title={t('No sponsors yet')} action={<Button icon={Plus} onClick={() => open(empty)}>{t('New sponsor')}</Button>}>
            {t('Add the first channel: its id and a price per member.')}
          </EmptyState>
        </Card>
      ) : (
        list.items.length > 0 && (
          <div className="admin-list admin-actions-below">
            <DataTable
              caption={t('Sponsors')}
              rows={rows}
              rowKey={(c) => String(c.id)}
              columns={columns}
              rowClass={(c) => (c.state === 'pending' ? 'row-warn' : undefined)}
              toolbar={
                <>
                  <FilterChips label={t('Filter campaigns')} items={chips} value={filter} onChange={(id) => setQs({ filter: id || null })} />
                  <span className="toolbar-note muted small">{t('Prices are in {asset}. Every price is per 100 members who stay the full term (shorter stays pay a share, see Pricing) or per 100 unique banner views.', { asset })}</span>
                </>
              }
              empty={<EmptyState icon={Megaphone} title={t('No results')} action={<Button variant="secondary" onClick={() => setQs({ filter: null })}>{t('Clear filters')}</Button>} />}
              actions={(c) => {
                if (c.advertiser && c.state === 'pending')
                  return (
                    <span className="tp-actions">
                      <Button size="sm" icon={Check} disabled={busy} onClick={() => void act(() => api.adminAds.decide(c.id, true), t('Approved'))}>{t('Approve')}</Button>
                      <Button size="sm" variant="danger" icon={X} disabled={busy} onClick={() => setReject(c)}>{t('Reject')}</Button>
                    </span>
                  )
                const items = []
                if (kindOf(c) === 'join' && wantsReadiness(c.state) && c.readiness !== 'covered') items.push({ key: 'bots', label: t('Member bots'), icon: <Bot aria-hidden />, onSelect: () => setBots(c) })
                if (!c.advertiser) items.push({ key: 'edit', label: t('Edit'), icon: <Pencil aria-hidden />, onSelect: () => open(c) })
                if (c.advertiser && (c.state === 'active' || c.state === 'paused'))
                  items.push({ key: 'pause', label: c.state === 'active' ? t('Pause') : t('Resume'), icon: c.state === 'active' ? <Pause aria-hidden /> : <Play aria-hidden />, onSelect: () => void act(() => api.adminAds.pause(c.id), t(c.state === 'active' ? 'Paused' : 'Resumed')) })
                if (c.advertiser && c.state !== 'rejected' && c.state !== 'pending' && c.state !== 'deleted')
                  items.push({ key: 'end', label: t('End campaign'), icon: <Trash2 aria-hidden />, danger: true, onSelect: () => setRemove(c) })
                return items.length ? <ActionMenu items={items} label={t('Actions for {name}', { name: c.title })} /> : null
              }}
            />
          </div>
        )
      )}
      <Dialog open={!!bots} onClose={() => setBots(null)} title={bots ? t('Member bots for “{title}”', { title: bots.title }) : ''} actions={<Button variant="secondary" onClick={() => setBots(null)}>{t('Close')}</Button>}>
        {bots && <MemberBotsPanel id={bots.id} admin onState={() => data.reload()} />}
      </Dialog>
      <Prompt
        open={!!reject}
        title={t('Reject this campaign?')}
        body={reject ? t('“{title}” is refused and whatever was put into it goes back to the advertiser.', { title: reject.title }) : ''}
        label={t('Reason (shown to the advertiser)')}
        multiline
        confirmLabel={t('Reject')}
        danger
        onConfirm={(note) => {
          const c = reject
          setReject(null)
          if (c) void act(() => api.adminAds.decide(c.id, false, note.trim()), t('Rejected'))
        }}
        onClose={() => setReject(null)}
      />
      <Confirm
        open={!!remove}
        title={t('End this campaign?')}
        body={remove ? t('“{title}” stops now and its unspent budget goes back to the advertiser.', { title: remove.title }) : ''}
        confirmLabel={t('End campaign')}
        onConfirm={() => {
          const c = remove
          setRemove(null)
          if (c) void act(() => api.adminAds.remove(c.id), t('Campaign ended'))
        }}
        onClose={() => setRemove(null)}
      />
    </AdsLayout>
  )
}

