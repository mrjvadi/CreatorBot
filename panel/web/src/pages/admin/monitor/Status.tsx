import { useState } from 'react'
import { Activity, Bot as BotIcon, Server as ServerIcon } from 'lucide-react'
import { monitorApi, type Component, type Names, type Server } from '../../../monitorApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Button, Card, CardHeader, Confirm, DataTable, DateText, EmptyState, ErrorState, Pagination, SearchBox, Select, Skeleton, Stat, StatusChip, useToast, type Column } from '../../../ui'
import { Meter, useFail, useLive, usePageSize } from '../shared'
import { BotName, botTitle, Ltr, MONITOR, MonitorPage, StateChip, toLatin } from './common'

export function MonitorStatusPage() {
  const { t } = useT()
  const live = useLive(monitorApi.overview, [], 30_000)
  const data = live.data
  if (live.loading) return <MonitorPage tab=""><Skeleton.List rows={6} /></MonitorPage>
  if (!data) return <MonitorPage tab=""><ErrorState error={live.error} onRetry={live.reload} /></MonitorPage>
  const all = data.components ?? []
  const bots = all.filter((c) => c.kind === 'bot')
  return (
    <MonitorPage tab="">
      <div className="mon-stats">
        <Stat label={t('Bots running')} value={t('{up} of {all}', { up: n(bots.filter((c) => c.state === 'running').length), all: n(bots.length) })} />
        <Stat label={t('Open alerts')} value={n(data.open_alerts)} to={`${MONITOR}/alerts`} tone={data.open_alerts ? 'amber' : 'blue'} />
        <Stat label={t('Open errors')} value={n(data.open_errors)} to={`${MONITOR}/errors`} />
      </div>
      <div className="mon-grid">
        <Servers servers={data.servers ?? []} />
        <Services items={all.filter((c) => c.kind !== 'bot')} onChange={live.reload} />
      </div>
      <Bots bots={bots} names={data.names} />
      <p className="mon-note">{t('Read at')} <DateText iso={data.at} style="datetime" /></p>
    </MonitorPage>
  )
}

function Servers({ servers }: { servers: Server[] }) {
  const { t } = useT()
  return (
    <Card as="section">
      <CardHeader title={t('Servers')} />
      {servers.length === 0 && <EmptyState icon={ServerIcon} title={t('No server has reported yet.')} />}
      <ul className="mon-list">
        {servers.map((s) => {
          const mem = s.mem_total_mb ?? 0
          const used = mem - (s.mem_available_mb ?? 0)
          return (
            <li key={s.server} className="mon-server">
              <div className="mon-line">
                <b><Ltr>{s.server}</Ltr></b>
                <StatusChip tone={s.silent ? 'danger' : 'ok'}>{s.silent ? t('Silent') : t('Reporting')}</StatusChip>
              </div>
              {mem > 0 && <Gauge value={used} max={mem} label={t('Memory: {used} of {all} GB', { used: n(used / 1024, { maximumFractionDigits: 1 }), all: n(mem / 1024, { maximumFractionDigits: 1 }) })} />}
              {s.disk.total_mb > 0 && <Gauge value={s.disk.total_mb - s.disk.free_mb} max={s.disk.total_mb} label={t('Disk: {free} GB free', { free: n(Math.floor(s.disk.free_mb / 1024)) })} />}
              <span className="mon-sub">{t('Last report')} <DateText iso={s.last_heartbeat} /></span>
            </li>
          )
        })}
      </ul>
    </Card>
  )
}

// The meter's own label is for screen readers; the same words are shown.
function Gauge({ value, max, label }: { value: number; max: number; label: string }) {
  return (
    <div>
      <span className="mon-sub" aria-hidden>{label}</span>
      <Meter value={value} max={max} label={label} />
    </div>
  )
}

function Services({ items, onChange }: { items: Component[]; onChange: () => void }) {
  const { t } = useT()
  const fail = useFail()
  const toast = useToast()
  const [drop, setDrop] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  // A service seen both as a container and by its health address is one line,
  // and shows the worse of the two.
  const byName = new Map<string, Component>()
  for (const c of [...items].sort((a, b) => a.name.localeCompare(b.name))) {
    const seen = byName.get(c.name)
    if (!seen || seen.state === 'running') byName.set(c.name, c)
  }
  const list = [...byName.values()].sort((a, b) => Number(a.state === 'running') - Number(b.state === 'running'))
  const forget = async () => {
    setBusy(true)
    try {
      await monitorApi.forget(drop!)
      toast('ok', t('No longer watched'))
      onChange()
    } catch (e) {
      fail(e)
    }
    setBusy(false)
    setDrop(null)
  }
  return (
    <Card as="section">
      <CardHeader title={t('Central services')} />
      {list.length === 0 && <EmptyState icon={Activity} title={t('No service has been seen yet.')} />}
      <ul className="mon-list mon-services">
        {list.map((c) => (
          <li key={c.name} className="mon-line">
            <Ltr>{c.name}</Ltr>
            <span className="mon-end">
              {c.state !== 'running' && <Button size="sm" variant="ghost" onClick={() => setDrop(c.name)}>{t('Stop watching')}</Button>}
              <StateChip state={c.state} />
            </span>
          </li>
        ))}
      </ul>
      <Confirm
        open={drop !== null}
        title={t('Stop watching {name}?', { name: drop ?? '' })}
        consequence={t('Only for a service you removed on purpose. Its history stays, and it is watched again if it comes back.')}
        confirmLabel={t('Stop watching')}
        busy={busy}
        onConfirm={forget}
        onClose={() => setDrop(null)}
      />
    </Card>
  )
}

function Bots({ bots, names }: { bots: Component[]; names?: Names }) {
  const { t } = useT()
  const size = usePageSize()
  const [q, setQ] = useState('')
  const [only, setOnly] = useState('')
  const [page, setPage] = useState(1)
  const want = toLatin(q.trim()).toLowerCase()
  const text = (c: Component) => `${botTitle(names, c.name)} ${names?.[c.name]?.owner ?? ''} ${c.name} ${c.product ?? ''} ${c.server ?? ''}`.toLowerCase()
  const found = bots
    .filter((c) => (!only || (only === 'problem' ? c.state !== 'running' : c.state === only)) && text(c).includes(want))
    .sort((a, b) => Number(a.state === 'running') - Number(b.state === 'running') || botTitle(names, a.name).localeCompare(botTitle(names, b.name)))
  const shown = Math.min(page, Math.max(1, Math.ceil(found.length / size)))
  const columns: Column<Component>[] = [
    { key: 'name', primary: true, header: t('Bot'), cell: (c) => <BotName id={c.name} names={names} /> },
    { key: 'state', status: true, header: t('State'), cell: (c) => <StateChip state={c.state} /> },
    { key: 'product', header: t('Product'), cell: (c) => (c.product ? <Ltr>{`${c.product} ${c.version ?? ''}`}</Ltr> : '—') },
    { key: 'server', header: t('Server'), cell: (c) => (c.server ? <Ltr>{c.server}</Ltr> : '—') },
    { key: 'since', header: t('Since when'), nowrap: true, cell: (c) => <DateText iso={c.since} /> },
  ]
  return (
    <section className="mon-bots" aria-label={t('Bots')}>
      <h2 className="mon-h">{t('Bots')}</h2>
      <div className="mon-filters">
        <SearchBox value={q} onSearch={(v) => { setQ(v); setPage(1) }} label={t('Find a bot')} placeholder={t('Bot @username, owner id or instance id')} />
        <Select aria-label={t('State')} value={only} onChange={(e) => { setOnly(e.target.value); setPage(1) }}>
          <option value="">{t('All states')}</option>
          <option value="problem">{t('Not running')}</option>
          <option value="failed">{t('Broken')}</option>
          <option value="running">{t('Running')}</option>
        </Select>
      </div>
      <DataTable<Component>
        caption={t('Bots')}
        rows={found.slice((shown - 1) * size, shown * size)}
        rowKey={(c) => c.id}
        columns={columns}
        empty={<EmptyState icon={BotIcon} title={t('No bot matches.')} />}
        footer={found.length > size && <Pagination page={shown} pageSize={size} total={found.length} onPage={setPage} />}
      />
    </section>
  )
}
