import { useState } from 'react'
import { Cpu, HardDrive, Layers, Pause, ServerCog, Settings2, Tag as TagIcon, Users } from 'lucide-react'
import { api, type Server, type ServerRole } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { Progress } from '../../chart'
import { Badge, Button, Card, DateText, Dialog, EmptyState, ErrorState, Field, LinkButton, PageHeader, SearchBox, Select, Skeleton, StatusChip, Switch, Textarea, TextInput, useToast, type Tone } from '../../ui'
import { FilterChips, useFail, useHashQuery, useLive } from './shared'
import '../../styles/pages/admin-servers.css'

const roleLabels = {
  general: 'General hosting',
  free: 'Free bots only',
  paid: 'Paid bots only',
  backup: 'Backup server',
} satisfies Record<ServerRole, string>

// Tags are the main control; of the old roles only general and backup stay
// selectable. A server that still carries free/paid keeps showing it.
const pickableRoles: ServerRole[] = ['general', 'backup']

const STALE_MS = 2 * 60_000

type View = Server & { state: 'offline' | 'draining' | 'active'; ratio: number }

function view(s: Server): View {
  const seen = new Date(s.last_seen).getTime()
  const state = isNaN(seen) || Date.now() - seen > STALE_MS ? 'offline' : s.draining ? 'draining' : 'active'
  return { ...s, state, ratio: s.capacity ? s.used / s.capacity : 1 }
}

export function AdminServersPage() {
  const { t, tn } = useT()
  const [query, setQuery] = useHashQuery()
  const q = query.get('q') ?? ''
  const roleFilter = query.get('role') ?? ''
  const tagFilter = query.get('tag') ?? ''
  const [selected, setSelected] = useState<Server | null>(null)
  const list = useLive(() => api.admin.servers(), [], 30_000)
  const head = (sum?: string) => <PageHeader title={t('Servers')} lead={t('The machines your bots run on.')} action={sum ? <Badge tone="neutral">{sum}</Badge> : undefined} />

  if (list.loading)
    return (
      <>
        {head()}
        <Skeleton.Tiles count={3} />
      </>
    )
  if (list.error || !list.data)
    return (
      <>
        {head()}
        <ErrorState error={list.error} onRetry={list.reload} />
      </>
    )
  const rows = list.data.items.map(view).sort((a, b) => {
    const rank = (v: View) => (v.state === 'offline' ? 0 : v.state === 'draining' ? 1 : 2)
    return rank(a) - rank(b) || b.ratio - a.ratio
  })
  const visible = rows.filter((s) => (!roleFilter || (s.role ?? 'general') === roleFilter) && (!tagFilter || (tagFilter === '-' ? !(s.tags ?? []).length : (s.tags ?? []).includes(tagFilter))) && (s.id + ' ' + s.region).toLowerCase().includes(q.trim().toLowerCase()))
  const tagSlots = list.data.tag_slots ?? []
  const tagNames = Array.from(new Set(rows.flatMap((s) => s.tags ?? []))).sort()
  const used = rows.reduce((x, s) => x + s.used, 0)
  const cap = rows.reduce((x, s) => x + s.capacity, 0)
  const roleCount = (r: string) => rows.filter((s) => (s.role ?? 'general') === r).length
  const roleChips = [{ id: '', label: t('All'), count: rows.length }, ...Object.entries(roleLabels).filter(([r]) => roleCount(r) > 0).map(([r, l]) => ({ id: r, label: t(l), count: roleCount(r) }))]
  const filtered = q !== '' || roleFilter !== '' || tagFilter !== ''

  return (
    <>
      {head(rows.length ? tn('{n} server · {used} of {cap} slots used', '{n} servers · {used} of {cap} slots used', rows.length, { n: n(rows.length), used: n(used), cap: n(cap) }) : undefined)}
      {tagSlots.length > 0 && (
        <Card className="p3-tagstrip">
          <div className="p3-tagstrip-head"><TagIcon aria-hidden size={16} /><strong>{t('Free slots by tag')}</strong><span className="muted small">{t('Pick a tag to see its servers')}</span></div>
          <div className="p3-tagslots">
            {tagSlots.map((x) => {
              const pct = x.total ? (100 * (x.total - x.free)) / x.total : 100
              return (
                <button key={x.tag} type="button" aria-pressed={tagFilter === x.tag} className={'p3-tagslot' + (tagFilter === x.tag ? ' is-on' : '')} title={t('{free} free of {total}, {n} servers', { free: n(x.free), total: n(x.total), n: n(x.servers) })} onClick={() => setQuery({ tag: tagFilter === x.tag ? null : x.tag }, true)}>
                  <span className="p3-tagslot-top"><strong>{x.tag}</strong><span>{t('{free} free of {total}', { free: n(x.free), total: n(x.total) })}</span></span>
                  <Progress value={pct} auto ariaLabel={t('Capacity of {name}', { name: x.tag })} size="sm" />
                </button>
              )
            })}
          </div>
        </Card>
      )}
      <div className="p3-toolbar">
        <SearchBox value={q} label={t('Search servers')} onSearch={(value) => setQuery({ q: value || null }, true)} />
        <Select aria-label={t('Tags')} value={tagFilter} onChange={(event) => setQuery({ tag: event.target.value || null }, true)}>
          <option value="">{t('All tags')}</option>
          <option value="-">{t('No tags')}</option>
          {tagNames.map((x) => <option key={x} value={x}>{x}</option>)}
        </Select>
        <FilterChips label={t('Server role')} items={roleChips} value={roleFilter} onChange={(id) => setQuery({ role: id || null }, true)} />
      </div>
      {visible.length === 0 ? (
        <EmptyState icon={ServerCog} title={t(filtered ? 'No results' : 'No server has reported yet')} action={filtered ? <Button variant="secondary" onClick={() => setQuery({ q: null, role: null, tag: null }, true)}>{t('Clear filters')}</Button> : undefined}>
          {!filtered && t('A server shows up here once its agent starts reporting.')}
        </EmptyState>
      ) : (
        <div className="p3-srv-grid">
          {visible.map((s) => <ServerCard key={s.id} s={s} onEdit={() => setSelected(s)} onApplied={list.reload} />)}
        </div>
      )}
      {selected && <PlacementDialog server={selected} onClose={() => setSelected(null)} onSaved={list.reload} />}
    </>
  )
}

function ServerCard({ s, onEdit, onApplied }: { s: View; onEdit: () => void; onApplied: () => void }) {
  const { t } = useT()
  const ramTotal = s.mem_total_mb ?? 0
  const ramUsed = Math.max(0, ramTotal - (s.mem_available_mb ?? 0))
  const cores = s.cpu_count ?? 0
  const load = s.load1 ?? 0
  const role = s.role ?? 'general'
  return (
    <Card className={'p3-srv is-' + s.state} as="article">
      <header className="p3-srv-head">
        <span className="p3-srv-icon"><ServerCog aria-hidden /></span>
        <div className="p3-srv-title">
          <h2><code dir="ltr">{s.id}</code></h2>
          <span className="muted small">{s.region || '—'} · <DateText iso={s.last_seen} style="relative" /></span>
        </div>
        <ServerChip s={s} />
      </header>
      <div className="p3-srv-chips">
        <Badge tone={role === 'backup' ? 'orange' : 'neutral'}>{t(roleLabels[role])}</Badge>
        {s.placement_paused && <StatusChip tone="warn" icon={Pause}>{t('Paused')}</StatusChip>}
        {(s.tags ?? []).map((x) => <span key={x} className="p3-tag"><TagIcon aria-hidden />{x}</span>)}
        {!(s.tags ?? []).length && <span className="muted small">{t('No tags')}</span>}
        {s.accept_untagged === false && <span className="muted small">{t('Tagged plans only')}</span>}
      </div>
      <div className="p3-srv-bars">
        <Progress auto ariaLabel={t('Capacity of {name}', { name: s.id })} value={s.used} max={s.capacity} label={<span className="p3-bar-label"><Layers aria-hidden />{t('Bot slots')}</span>} valueText={t('{used} of {cap} bots', { used: n(s.used), cap: n(s.capacity) })} />
        {s.host_known ? (
          <>
            <Progress auto ariaLabel={t('Memory')} value={ramUsed} max={ramTotal} label={<span className="p3-bar-label"><HardDrive aria-hidden />{t('Memory')}</span>} valueText={t('{free} free of {total}', { free: gb(s.mem_available_mb ?? 0, t), total: gb(ramTotal, t) })} />
            <Progress auto ariaLabel={t('CPU load')} value={load} max={Math.max(cores, 1)} label={<span className="p3-bar-label"><Cpu aria-hidden />{t('CPU load')}</span>} valueText={t('{load} on {cores} cores', { load: n(Math.round(load * 100) / 100), cores: n(cores) })} />
          </>
        ) : (
          <p className="muted small p3-srv-nohost">{t('Memory and CPU are not reported yet')}</p>
        )}
      </div>
      <Suggestion s={s} onApplied={onApplied} />
      <footer className="p3-srv-actions">
        <Button variant="secondary" icon={Settings2} onClick={onEdit}>{t('Edit server policy')}</Button>
        <LinkButton variant="ghost" icon={Users} to={'/admin/instances?' + new URLSearchParams({ server: s.id })}>{t('Users’ bots')}</LinkButton>
      </footer>
    </Card>
  )
}

function gb(mb: number, t: (k: string, p?: Record<string, string | number>) => string): string {
  return mb >= 1024 ? t('{n} GB', { n: n(Math.round(mb / 102.4) / 10) }) : t('{n} MB', { n: n(mb) })
}

// The advice is the server's own sentence; one tap sets the operator's number
// to it. It never changes anything by itself.
function Suggestion({ s, onApplied }: { s: View; onApplied: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const [busy, setBusy] = useState(false)
  if (!s.suggested_known || s.suggested_capacity === undefined)
    return <div className="p3-suggest is-unknown"><span className="muted small">{s.suggested_reason || t('Unknown')}</span></div>
  const want = s.suggested_capacity
  async function apply() {
    setBusy(true)
    try {
      await api.admin.setServerPlacement(s.id, { capacity: want, reason: t('Applied the suggested capacity') })
      toast('ok', t('Server placement updated'))
      onApplied()
    } catch (error) {
      fail(error)
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="p3-suggest">
      <div className="p3-suggest-main">
        <span className="muted small">{t('Suggested capacity')}</span>
        <strong>{n(want)}</strong>
        {want === s.capacity && <span className="muted small">{t('Already applied')}</span>}
        {want !== s.capacity && <Button size="sm" variant="secondary" loading={busy} onClick={() => void apply()}>{t('Apply {n}', { n: n(want) })}</Button>}
      </div>
      <span className="muted small">{s.suggested_reason}</span>
    </div>
  )
}

function ServerChip({ s }: { s: View }) {
  const { t } = useT()
  const tone: Tone = s.state === 'offline' ? 'danger' : s.state === 'draining' ? 'warn' : 'ok'
  const label = s.state === 'offline' ? t('Offline') : s.state === 'draining' ? t('Draining') : t('Active')
  return <StatusChip tone={tone}>{label}</StatusChip>
}

function PlacementDialog({ server, onClose, onSaved }: { server: Server; onClose: () => void; onSaved: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [paused, setPaused] = useState(Boolean(server.placement_paused))
  const [capacity, setCapacity] = useState(String(server.capacity))
  const [role, setRole] = useState<ServerRole>(server.role ?? 'general')
  const [tags, setTags] = useState<string[]>(server.tags ?? [])
  const [draft, setDraft] = useState('')
  const [accept, setAccept] = useState(server.accept_untagged !== false)
  const ceiling = server.agent_capacity
  const label = t('Edit server policy')
  const validCapacity = /^\d+$/.test(capacity)
  const changed = Number(capacity) !== server.capacity || role !== (server.role ?? 'general') || paused !== Boolean(server.placement_paused)
    || tags.join('\n') !== (server.tags ?? []).join('\n') || accept !== (server.accept_untagged !== false)
  function addTag() {
    const v = draft.trim()
    if (v && v.length <= 32 && !tags.includes(v) && tags.length < 12) setTags([...tags, v])
    setDraft('')
  }
  async function save() {
    if (busy || !reason.trim() || !validCapacity || !changed) return
    setBusy(true)
    try {
      await api.admin.setServerPlacement(server.id, { paused, capacity: Number(capacity) !== server.capacity ? Number(capacity) : undefined, role, tags, accept_untagged: accept, reason: reason.trim() })
      toast('ok', t('Server placement updated'))
      onSaved()
      onClose()
    } catch (error) {
      fail(error)
    } finally {
      setBusy(false)
    }
  }
  return <Dialog open onClose={() => { if (!busy) onClose() }} title={label} actions={<>
    <Button variant="secondary" disabled={busy} onClick={onClose}>{t('Cancel')}</Button>
    <Button loading={busy} disabled={!reason.trim() || !validCapacity || !changed} type="submit" form="server-placement-form">{t('Save')}</Button>
  </>}>
    <p className="p3-dlg-id"><code dir="ltr">{server.id}</code>{server.region && <span className="muted small"> · {server.region}</span>}</p>
    <form className="p3-form" id="server-placement-form" onSubmit={(event) => { event.preventDefault(); void save() }}>
      <fieldset className="p3-group">
        <legend>{t('Capacity')}</legend>
        <Field label={t('Capacity')} hint={ceiling ? t('Your number is the real limit; the agent refuses above its own ceiling of {n}', { n: n(ceiling) }) : undefined}>
          <TextInput type="number" min={0} value={capacity} required onChange={(event) => setCapacity(event.target.value)} />
        </Field>
        <Switch checked={paused} onChange={setPaused} label={t('Pause new bots')} hint={t('Running bots stay; only new installs skip this server.')} />
      </fieldset>
      <fieldset className="p3-group">
        <legend>{t('Which bots go here')}</legend>
        <Field label={t('Server tags')} hint={t('Changing tags moves no installed bot; only the next installs.')}>
          <div className="stack-sm">
            {tags.length > 0 && <div className="p3-srv-chips">{tags.map((x) => <button key={x} type="button" className="p3-tag is-removable" aria-label={x + ' ×'} onClick={() => setTags(tags.filter((y) => y !== x))}><TagIcon aria-hidden />{x}<span aria-hidden>×</span></button>)}</div>}
            <div className="p3-addtag">
              <TextInput value={draft} maxLength={32} placeholder={t('Add a tag')} onChange={(event) => setDraft(event.target.value)} onKeyDown={(event) => { if (event.key === 'Enter') { event.preventDefault(); addTag() } }} />
              <Button variant="secondary" type="button" onClick={addTag}>{t('Add a tag')}</Button>
            </div>
          </div>
        </Field>
        <Switch checked={accept} onChange={setAccept} label={t('Plans without tags also install here')} hint={t('Turn off to keep this server for tagged plans only.')} />
        <Field label={t('Server role')}>
          <Select value={role} onChange={(event) => setRole(event.target.value as ServerRole)}>
            {Object.entries(roleLabels).filter(([key]) => pickableRoles.includes(key as ServerRole) || key === (server.role ?? 'general')).map(([key, text]) => <option key={key} value={key}>{t(text)}</option>)}
          </Select>
        </Field>
        {role === 'backup' && <p className="muted small">{t('Backup servers are excluded from new bot placement.')}</p>}
      </fieldset>
      <fieldset className="p3-group">
        <legend>{t('Audit')}</legend>
        <Field label={t('Audit reason')} required>
          <Textarea required value={reason} maxLength={500} onChange={(event) => setReason(event.target.value)} />
        </Field>
      </fieldset>
    </form>
  </Dialog>
}
