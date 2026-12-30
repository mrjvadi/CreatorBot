import { useEffect, useState } from 'react'
import { Bot as BotIcon, Download, Info, Minus, Plus, Tag, Lock, Rocket, RotateCcw } from 'lucide-react'
import { api, adminLists, type Category, type Instance } from '../../api'
import { useT } from '../../i18n'
import { useMe } from '../../App'
import { Link, n } from '../../lib'
import { planSeats } from '../botSeats'
import { Button, Badge, CopyField, DataTable, DateText, Dialog, EmptyState, ErrorState, Field, NumberText, Notice, PageHeader, Pagination, SearchBox, Select, Skeleton, StatusChip, TextInput, useToast, type Column, type Tone } from '../../ui'
import { ActionMenu, adsCall, FilterChips, useFail, useHashQuery, useLive, UserId, type MenuItem, lastPage, usePageSize } from './shared'
import { RollbackConfirm, UpgradeDialog, VersionFacts } from './InstanceUpgrade'
import { downloadCsv } from './p3-a-csv'
import '../../styles/pages/admin.css'
import '../../styles/pages/admin-instances.css'

const HEALTH: Record<string, { tone: Tone; label: string }> = {
  healthy: { tone: 'ok', label: 'Healthy' },
  starting: { tone: 'warn', label: 'Starting' },
  unhealthy: { tone: 'danger', label: 'Unhealthy' },
  stopped: { tone: 'danger', label: 'Stopped' },
  unknown: { tone: 'neutral', label: 'Unknown' },
}

export function AdminInstancesPage() {
  const { t, tn } = useT()
  const me = useMe()
  const toast = useToast()
  const fail = useFail()
  const [qs, setQs] = useHashQuery()
  const q = qs.get('q') ?? ''
  const server = qs.get('server') ?? ''
  const status = HEALTH[qs.get('status') ?? ''] ? (qs.get('status') as string) : ''
  const pageSize = usePageSize()
  const page = Math.max(1, Number(qs.get('page')) || 1)
  const list = useLive(() => adminLists.instances({ q, status, server, limit: pageSize, offset: (page - 1) * pageSize }), [q, status, server, page, pageSize])
  const counts = useLive(async () => {
    const ids = ['healthy', 'unhealthy', 'starting', 'stopped', 'unknown']
    const [all, ...rest] = await Promise.all([undefined, ...ids].map((st) => adminLists.instances({ q, status: st, server, limit: 1, offset: 0 })))
    return { '': all?.total ?? 0, ...Object.fromEntries(ids.map((id, k) => [id, rest[k]?.total ?? 0])) } as Record<string, number>
  }, [q, server])
  const [slots, setSlots] = useState<Instance | null>(null)
  const [cat, setCat] = useState<Instance | null>(null)
  const [info, setInfo] = useState<Instance | null>(null)
  const [upg, setUpg] = useState<Instance | null>(null)
  const [back, setBack] = useState<Instance | null>(null)

  const total = list.data?.total ?? 0
  const mode = useLive(() => (me.ads ? adsCall(api.adminAds.settings()).then((s) => s.platform_buttons) : Promise.resolve(undefined)), [me.ads])
  useEffect(() => {
    if (list.data && list.data.items.length === 0 && page > 1) {
      const last = lastPage(list.data.total ?? 0, pageSize)
      setQs({ page: last > 1 ? String(last) : null }, true)
    }
  }, [list.data, page, pageSize, setQs])

  const filtered = q !== '' || status !== '' || server !== ''
  const clear = () => setQs({ q: null, status: null, server: null, page: null })
  const chips = [
    { id: '', label: t('All') },
    { id: 'healthy', label: t('Healthy') },
    { id: 'unhealthy', label: t('Unhealthy') },
    { id: 'starting', label: t('Starting') },
    { id: 'stopped', label: t('Stopped') },
    { id: 'unknown', label: t('Unknown') },
  ].map((c) => ({ ...c, count: counts.data?.[c.id] }))
  const exportCsv = () => downloadCsv('bots.csv', [t('Bot'), '@' + t('Username'), t('Owner'), t('Plan'), t('Server'), t('Health'), t('Term')], (list.data?.items ?? []).map((i) => [i.title, i.username, i.user.replace(/^user:/, ''), i.product_title + ' / ' + i.plan_title, i.server ?? '', i.health, i.expires_at]))

  const menu = (i: Instance) => {
    const items: MenuItem[] = [
      { key: 'info', label: t('Bot details'), icon: <Info aria-hidden />, onSelect: () => setInfo(i) },
      i.free
        ? { key: 'slots', label: t('Set platform buttons'), icon: <Lock aria-hidden />, onSelect: () => setSlots(i) }
        : { key: 'slots', label: t('Set platform buttons'), icon: <Lock aria-hidden />, disabled: true, reason: mode.data === 'all' ? t('While “All bots” is on, a paid bot carries at least one button; a number is set only for free bots') : t('On a paid plan the bot owner decides') },
    ]
    const going = i.upgrade?.state === 'upgrading' || i.upgrade?.state === 'pending'
    items.push(
      going
        ? { key: 'upg', label: t('Update…'), icon: <Rocket aria-hidden />, disabled: true, reason: t('This bot is being updated right now') }
        : { key: 'upg', label: t('Update…'), icon: <Rocket aria-hidden />, onSelect: () => setUpg(i) },
      !i.prev_version
        ? { key: 'back', label: t('Go back to the previous version'), icon: <RotateCcw aria-hidden />, disabled: true, reason: t('This bot was never updated') }
        : going
          ? { key: 'back', label: t('Go back to the previous version'), icon: <RotateCcw aria-hidden />, disabled: true, reason: t('This bot is being updated right now') }
          : { key: 'back', label: t('Go back to the previous version'), icon: <RotateCcw aria-hidden />, onSelect: () => setBack(i) },
    )
    if (me.ads) items.push({ key: 'cat', label: t('Change ad category'), icon: <Tag aria-hidden />, onSelect: () => setCat(i) })
    return <ActionMenu items={items} label={t('Actions for {name}', { name: i.title || '@' + i.username })} />
  }

  const columns: Column<Instance>[] = [
    {
      key: 'bot',
      header: t('Bot'),
      primary: true,
      cell: (i) => (
        <span className="cell-bot">
          <span>{i.title || '@' + i.username}</span>
          {i.title && (
            <span className="muted small ltr" dir="ltr">
              @{i.username}
            </span>
          )}
        </span>
      ),
    },
    { key: 'health', header: t('Health'), status: true, cell: (i) => <HealthChip h={i.health} /> },
    { key: 'owner', header: t('Owner'), cell: (i) => /^user:[0-9]+$/.test(i.user) ? <Link to={'/admin/users/' + i.user.slice(5)}><UserId id={i.user} /></Link> : <UserId id={i.user} /> },
    { key: 'server', header: t('Server'), cell: (i) => i.server ? <Link to={'/admin/servers?' + new URLSearchParams({ q: i.server })}><code>{i.server}</code></Link> : '—' },
    {
      key: 'plan',
      header: t('Plan'),
      cell: (i) => (
        <span>
          {i.product_title} · {i.plan_title} {i.free && <Badge tone="neutral">{t('Free')}</Badge>}
        </span>
      ),
    },
    { key: 'exp', header: t('Term'), cell: (i) => <ExpiryCell i={i} /> },
    {
      key: 'slots',
      header: <span title={t('Platform buttons') + ' — ' + t('Buttons the platform places on this bot')}>{t('Join button')}</span>,
      align: 'end',
      cell: (i) => <NumberText value={planSeats(i.free, i.platform_slots, mode.data ?? undefined) ?? i.platform_slots} />,
    },
  ]

  return (
    <>
      <PageHeader title={t('Users’ bots')} lead={t('Every bot rented on the platform.')} action={<Button variant="secondary" icon={Download} disabled={!list.data?.items.length} onClick={exportCsv}>{t('Export CSV')}</Button>} />
      <div className={'admin-list p3-inst' + (list.refreshing ? ' is-refreshing' : '')} aria-busy={list.refreshing || undefined}>
        {list.loading ? (
          <Skeleton.List rows={8} />
        ) : list.error || !list.data ? (
          <ErrorState error={list.error} onRetry={list.reload} />
        ) : (
          <DataTable
            caption={t('Users’ bots')}
            rows={list.data.items}
            rowKey={(i) => i.id}
            columns={columns}
            actions={menu}
            actionsAt="end"
            toolbar={
              <>
                <SearchBox value={q} onSearch={(v) => setQs({ q: v || null, page: null }, true)} label={t('Search bots')} placeholder={t('Name, @username or user id')} />
                {server && <Button variant="secondary" onClick={() => setQs({ server: null, page: null })}>{t('Server')} <bdi>{server}</bdi> ×</Button>}
                <FilterChips label={t('Filter by health')} items={chips} value={status} onChange={(id) => setQs({ status: id || null, page: null })} />
                <span className="toolbar-count muted small" role="status" aria-live="polite">
                  {tn('{n} bot', '{n} bots', total, { n: n(total) })}
                </span>
              </>
            }
            empty={
              filtered ? (
                <EmptyState icon={BotIcon} title={t('No results')} action={<Button variant="secondary" onClick={clear}>{t('Clear filters')}</Button>}>
                  {t('Nothing matches your search. Clear it to see everything.')}
                </EmptyState>
              ) : (
                <EmptyState icon={BotIcon} title={t('No bots have been rented yet')} />
              )
            }
            footer={<Pagination page={page} pageSize={pageSize} total={total} onPage={(p) => setQs({ page: p > 1 ? String(p) : null })} />}
          />
        )}
      </div>

      <SlotsDialog inst={slots} onClose={() => setSlots(null)} onDone={() => { setSlots(null); toast('ok', t('Buttons updated')); list.reload() }} fail={fail} />
      <CategoryDialog inst={cat} onClose={() => setCat(null)} onDone={() => { setCat(null); toast('ok', t('Category saved')) }} fail={fail} />
      <UpgradeDialog inst={upg} onClose={() => setUpg(null)} onDone={() => list.reload()} />
      <RollbackConfirm inst={back} onClose={() => setBack(null)} onDone={() => { setBack(null); list.reload() }} />
      <Dialog open={!!info} onClose={() => setInfo(null)} title={info ? info.title || '@' + info.username : ''} actions={<Button variant="secondary" onClick={() => setInfo(null)}>{t('Close')}</Button>}>
        {info && (
          <div className="stack-sm">
            <CopyField label={t('Bot id')} value={info.id} />
            <dl className="kv">
              <VersionFacts i={info} />
              <dt>{t('Server')}</dt>
              <dd className="ltr" dir="ltr">{info.server || '—'}</dd>
              <dt>{t('Created')}</dt>
              <dd><DateText iso={info.created_at} style="datetime" /></dd>
              <dt>{t('Subscription')}</dt>
              <dd><DateText iso={info.expires_at} style="datetime" /></dd>
            </dl>
          </div>
        )}
      </Dialog>
    </>
  )
}

export function HealthChip({ h }: { h: string }) {
  const { t } = useT()
  const x = HEALTH[h] ?? HEALTH.unknown!
  return <StatusChip tone={x.tone}>{t(x.label)}</StatusChip>
}

export function ExpiryCell({ i }: { i: Instance }) {
  const { t } = useT()
  const exp = new Date(i.expires_at).getTime()
  const days = (exp - Date.now()) / 86_400_000
  if (isNaN(exp)) return <span>—</span>
  if (days < 0) return <StatusChip tone="danger">{t('Expired')}</StatusChip>
  const left = Math.ceil(days)
  const text = left <= 1 && days < 1 ? t('Ends today') : t('{n} days left', { n: n(left) })
  return (
    <span className="p3-term">
      <DateText iso={i.expires_at} style="date" />
      {days <= 7 ? <StatusChip tone="warn">{text}</StatusChip> : <span className="muted small">{text}</span>}
    </span>
  )
}

function SlotsDialog({ inst, onClose, onDone, fail }: { inst: Instance | null; onClose: () => void; onDone: () => void; fail: (e: unknown) => void }) {
  const { t } = useT()
  const me = useMe()
  const mode = useLive(() => (inst && me.ads ? adsCall(api.adminAds.settings()).then((s) => s.platform_buttons) : Promise.resolve(undefined)), [inst?.id, me.ads])
  const [v, setV] = useState('1')
  const [touched, setTouched] = useState(false)
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (inst) {
      setV(String(inst.platform_slots))
      setTouched(false)
    }
  }, [inst])
  const num = Number(v)
  const bad = !/^\d+$/.test(v.trim()) || num > 10
  async function save() {
    setTouched(true)
    if (bad || !inst) return
    setBusy(true)
    try {
      await api.admin.slots(inst.id, num)
      onDone()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  const step = (d: number) => setV(String(Math.min(10, Math.max(0, (Number.isFinite(num) ? num : 1) + d))))
  return (
    <Dialog
      open={!!inst}
      onClose={onClose}
      title={t('Set platform buttons')}
      actions={
        <>
          <Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button>
          <Button loading={busy} onClick={() => void save()}>{t('Save')}</Button>
        </>
      }
    >
      {inst && (
        <div className="stack-sm">
          <p>{t('How many membership buttons the platform rents on @{u}. 0 removes them all from this bot.', { u: inst.username })}</p>
          <p className="muted small">{t('Now: {n}', { n: n(inst.platform_slots) })}</p>
          {mode.data === 'off' && <Notice tone="warn">{t('Platform buttons are currently switched off for every bot (Ad pricing). This number applies when they are on again.')}</Notice>}
          <Field label={t('Number of buttons')} error={touched && bad ? t('A number from 0 to 10') : null}>
            <div className="stepper">
              <Button variant="secondary" aria-label={t('Fewer')} onClick={() => step(-1)} icon={Minus} />
              <TextInput ltr data-initial="" inputMode="numeric" value={v} onChange={(e) => setV(e.target.value)} onKeyDown={(e) => e.key === 'Enter' && void save()} />
              <Button variant="secondary" aria-label={t('More')} onClick={() => step(1)} icon={Plus} />
            </div>
          </Field>
        </div>
      )}
    </Dialog>
  )
}

function CategoryDialog({ inst, onClose, onDone, fail }: { inst: Instance | null; onClose: () => void; onDone: () => void; fail: (e: unknown) => void }) {
  const { t } = useT()
  const cats = useLive(() => (inst ? adsCall(api.ads.categories()) : Promise.resolve({ items: [] as Category[] })), [inst?.id])
  const [v, setV] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => setV(''), [inst])
  const items = (cats.data?.items ?? []).filter((c) => !c.archived)
  async function save() {
    if (!inst || !v) return
    setBusy(true)
    try {
      await api.adminAds.setCategory(inst.id, v)
      onDone()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog
      open={!!inst}
      onClose={onClose}
      title={t('Change ad category')}
      actions={
        <>
          <Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button>
          <Button loading={busy} disabled={!v} onClick={() => void save()}>{t('Save')}</Button>
        </>
      }
    >
      {inst && (
        <div className="stack-sm">
          <p>{t('The kind of channel @{u} serves decides what a member sent by it is worth.', { u: inst.username })}</p>
          {cats.error ? (
            <Notice tone="warn">{t('The ads service is not available')}</Notice>
          ) : (
            <Field label={t('Category')}>
              <Select data-initial="" value={v} onChange={(e) => setV(e.target.value)} disabled={cats.loading}>
                <option value="">{t('Choose a category')}</option>
                {items.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.title} ({n(c.rate_bps / 100)}{t('%')})
                  </option>
                ))}
              </Select>
            </Field>
          )}
        </div>
      )}
    </Dialog>
  )
}

