import { useState } from 'react'
import { ServerCog } from 'lucide-react'
import { api, type Server, type ServerRole } from '../../api'
import { useT } from '../../i18n'
import { Link, n } from '../../lib'
import { Badge, Button, DataTable, Dialog, DateText, EmptyState, ErrorState, Field, PageHeader, SearchBox, Select, Skeleton, StatusChip, Textarea, TextInput, useToast, type Column, type Tone } from '../../ui'
import { Meter, useFail, useHashQuery, useLive } from './shared'
import '../../styles/pages/admin.css'

const roleLabels = {
  general: 'General hosting',
  free: 'Free bots only',
  paid: 'Paid bots only',
  backup: 'Backup server',
} satisfies Record<ServerRole, string>

const STALE_MS = 2 * 60_000

type View = Server & { state: 'offline' | 'draining' | 'active'; ratio: number }

function view(s: Server): View {
  const seen = new Date(s.last_seen).getTime()
  const state = isNaN(seen) || Date.now() - seen > STALE_MS ? 'offline' : s.draining ? 'draining' : 'active'
  return { ...s, state, ratio: s.capacity ? s.used / s.capacity : 1 }
}

function memory(mb: number, t: (k: string, p?: Record<string, string | number>) => string): string {
  if (mb >= 1024) return t('{n} GB free', { n: n(Math.round(mb / 102.4) / 10) })
  return t('{n} MB free', { n: n(mb) })
}

export function AdminServersPage() {
  const { t, tn } = useT()
  const [query, setQuery] = useHashQuery()
  const q = query.get('q') ?? ''
  const roleFilter = query.get('role') ?? ''
  const [selected, setSelected] = useState<Server | null>(null)
  const list = useLive(() => api.admin.servers(), [], 30_000)
  const head = (sum?: string) => <PageHeader title={t('Servers')} lead={t('The machines your bots run on.')} action={sum ? <Badge tone="neutral">{sum}</Badge> : undefined} />

  if (list.loading)
    return (
      <>
        {head()}
        <Skeleton.List rows={4} />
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
  const visible = rows.filter((s) => (!roleFilter || (s.role ?? 'general') === roleFilter) && (s.id + " " + s.region).toLowerCase().includes(q.trim().toLowerCase()))
  const used = rows.reduce((x, s) => x + s.used, 0)
  const cap = rows.reduce((x, s) => x + s.capacity, 0)

  const columns: Column<View>[] = [
    { key: 'id', header: t('Name'), primary: true, cell: (s) => <code className="ltr" dir="ltr">{s.id}</code> },
    { key: 'role', header: t('Server role'), cell: (s) => <Badge tone={s.role === 'backup' ? 'info' : 'neutral'}>{t(roleLabels[s.role ?? 'general'])}</Badge> },
    { key: 'state', header: t('Status'), status: true, cell: (s) => <ServerChip s={s} /> },
    {
      key: 'cap',
      header: t('Capacity'),
      cell: (s) => (
        <div className="srv-cap">
          <span>{t('{used} of {cap} bots', { used: n(s.used), cap: n(s.capacity) })}</span>
          <Meter value={s.used} max={s.capacity} label={t('Capacity of {name}', { name: s.id })} />
        </div>
      ),
    },
    { key: 'mem', header: t('Memory'), cell: (s) => <span>{memory(s.memory_free_mb, t)}</span> },
    { key: 'seen', header: t('Last report'), cell: (s) => <DateText iso={s.last_seen} style="relative" /> },
    { key: 'region', header: t('Region'), hideOnCard: true, cell: (s) => (s.region ? <Badge tone="neutral">{s.region}</Badge> : <span className="muted">—</span>) },
  ]
  return (
    <>
      {head(rows.length ? tn('{n} server · {used} of {cap} slots used', '{n} servers · {used} of {cap} slots used', rows.length, { n: n(rows.length), used: n(used), cap: n(cap) }) : undefined)}
      <div className="admin-list admin-servers">
        <DataTable
          caption={t('Servers')}
          rows={visible}
          toolbar={<><SearchBox value={q} label={t('Search servers')} onSearch={(value) => setQuery({ q: value || null }, true)} />
          <Select aria-label={t('Server role')} value={roleFilter} onChange={(event) => setQuery({ role: event.target.value || null }, true)}>
            <option value="">{t('All roles')}</option>
            {Object.entries(roleLabels).map(([role, label]) => <option key={role} value={role}>{t(label)}</option>)}
          </Select></>}
          actions={(s) => <div className="row">
            <Link className="btn btn-secondary" to={'/admin/instances?' + new URLSearchParams({ server: s.id })}>{t('Users’ bots')}</Link>
            <Button variant="secondary" onClick={() => setSelected(s)}>{t('Edit server policy')}</Button>
          </div>}
          rowKey={(s) => s.id}
          columns={columns}
          rowClass={(s) => (s.state === 'offline' ? 'row-muted' : undefined)}
          empty={
            <EmptyState icon={ServerCog} title={t(q || roleFilter ? 'No results' : 'No server has reported yet')}>
              {!q && !roleFilter && t('A server shows up here once its agent starts reporting.')}
            </EmptyState>
          }
        />
      </div>
      {selected && <PlacementDialog server={selected} onClose={() => setSelected(null)} onSaved={list.reload} />}
    </>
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
  const limit = server.agent_capacity ?? server.capacity
  const label = t('Edit server policy')
  const validCapacity = /^\d+$/.test(capacity) && Number(capacity) <= limit
  const changed = Number(capacity) !== server.capacity || role !== (server.role ?? 'general') || paused !== Boolean(server.placement_paused)
  async function save() {
    if (busy || !reason.trim() || !validCapacity || !changed) return
    setBusy(true)
    try {
      await api.admin.setServerPlacement(server.id, { paused, capacity: Number(capacity) !== server.capacity ? Number(capacity) : undefined, role, reason: reason.trim() })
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
    <p><code>{server.id}</code></p>
    <form className="stack-sm" id="server-placement-form" onSubmit={(event) => { event.preventDefault(); void save() }}>
      <Field label={t('Capacity')} hint={t('Agent limit: {n} bots', { n: n(limit) })}>
        <TextInput type="number" min={0} max={limit} value={capacity} required onChange={(event) => setCapacity(event.target.value)} />
      </Field>
      <Field label={t('Server role')}>
        <Select value={role} onChange={(event) => setRole(event.target.value as ServerRole)}>
          {Object.entries(roleLabels).map(([key, text]) => <option key={key} value={key}>{t(text)}</option>)}
        </Select>
      </Field>
      <label className="row"><input type="checkbox" checked={paused} onChange={(event) => setPaused(event.target.checked)} />{t('Pause new bots')}</label>
      {role === 'backup' && <p className="muted small">{t('Backup servers are excluded from new bot placement.')}</p>}
      <Field label={t('Audit reason')} required>
        <Textarea required value={reason} maxLength={500} onChange={(event) => setReason(event.target.value)} />
      </Field>
    </form>
  </Dialog>
}
