import { useState, type FormEvent } from 'react'
import { AlertTriangle, Globe, Pause, Pencil, Play, Plus, RadioTower, Settings2, Terminal, Trash2, Unplug } from 'lucide-react'
import { useMe } from '../../App'
import { can } from '../../access'
import { edgesApi, type EdgeFleet, type EdgeRecord, type EdgeServer, type EdgeState } from '../../edgesApi'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { Badge, Button, Card, CardHeader, CopyButton, DateText, Dialog, EmptyState, ErrorState, Field, Notice, PageHeader, Skeleton, StatusChip, Switch, TextInput, useToast, type Tone } from '../../ui'
import { InboxFacts } from './EdgeInbox'
import { useFail, useLive } from './shared'
import '../../styles/pages/admin-edges.css'

const states: Record<EdgeState, { tone: Tone; label: string }> = {
  waiting: { tone: 'neutral', label: 'Waiting for the join code' },
  connecting: { tone: 'info', label: 'Connecting' },
  connected: { tone: 'ok', label: 'Connected' },
  not_answering: { tone: 'danger', label: 'Not answering' },
  paused: { tone: 'warn', label: 'Paused' },
  draining: { tone: 'warn', label: 'Draining' },
}

const recordStates: Record<EdgeRecord['state'], { tone: Tone; label: string }> = {
  ok: { tone: 'ok', label: 'Correct' },
  missing: { tone: 'warn', label: 'Missing' },
  wrong: { tone: 'danger', label: 'Wrong' },
  unknown: { tone: 'neutral', label: 'Could not check' },
}

type Open = { kind: 'add' } | { kind: 'settings' } | { kind: 'rename' | 'remove' | 'command'; edge: EdgeServer } | null

export function AdminEdgesPage() {
  const { t } = useT()
  const me = useMe()
  // Changing the set of edge servers is the owners'; the server checks too.
  const owner = can(me, 'owner')
  const list = useLive(() => edgesApi.list(), [], 15_000)
  const [open, setOpen] = useState<Open>(null)
  const head = (
    <PageHeader
      title={t('Edge servers')}
      lead={t('The only public address of the bots’ subscription pages.')}
      action={owner ? <Button icon={Plus} onClick={() => setOpen({ kind: 'add' })}>{t('Add a server')}</Button> : undefined}
    />
  )
  if (list.loading && !list.data)
    return (
      <>
        {head}
        <Skeleton.Tiles count={3} />
      </>
    )
  if (!list.data)
    return (
      <>
        {head}
        <ErrorState error={list.error} onRetry={list.reload} />
      </>
    )
  const fleet = list.data
  const close = () => setOpen(null)
  return (
    <>
      {head}
      <Domain fleet={fleet} owner={owner} onEdit={() => setOpen({ kind: 'settings' })} />
      <RequestsOut fleet={fleet} owner={owner} reload={list.reload} />
      {fleet.items.length === 0 ? (
        <EmptyState icon={RadioTower} title={t('No edge server yet')} action={owner ? <Button icon={Plus} onClick={() => setOpen({ kind: 'add' })}>{t('Add a server')}</Button> : undefined}>
          {t('Add a fresh Ubuntu server with a public IP; you get one command to run on it.')}
        </EmptyState>
      ) : (
        <div className="eg-grid">
          {fleet.items.map((edge) => (
            <EdgeCard key={edge.id} edge={edge} fleet={fleet} owner={owner} reload={list.reload} onOpen={(kind) => setOpen({ kind, edge })} />
          ))}
        </div>
      )}
      {fleet.settings.base_domain !== '' && fleet.records.length > 0 && <Records records={fleet.records} />}
      {open?.kind === 'add' && <AddDialog onClose={close} onDone={list.reload} />}
      {open?.kind === 'settings' && <SettingsDialog fleet={fleet} onClose={close} onDone={list.reload} />}
      {open?.kind === 'rename' && <RenameDialog edge={open.edge} onClose={close} onDone={list.reload} />}
      {open?.kind === 'remove' && <RemoveDialog edge={open.edge} bots={fleet.bots} onClose={close} onDone={list.reload} />}
      {open?.kind === 'command' && (
        <Dialog open onClose={close} title={t('Install or update {name}', { name: open.edge.name })} actions={<Button variant="secondary" onClick={close}>{t('Close')}</Button>}>
          <p className="muted small">{t('Running it again replaces the program and keeps the server’s key.')}</p>
          <Command command={open.edge.command} />
        </Dialog>
      )}
    </>
  )
}

function Domain({ fleet, owner, onEdit }: { fleet: EdgeFleet; owner: boolean; onEdit: () => void }) {
  const { t } = useT()
  const s = fleet.settings
  return (
    <Card className="eg-domain">
      <Globe aria-hidden />
      <div className="eg-domain-text">
        <span className="muted small">{t('Bots’ base domain')}</span>
        <strong>{s.base_domain ? <bdi dir="ltr">{s.base_domain}</bdi> : t('Not set')}</strong>
        <span className="muted small">{t('{n} bots have an address', { n: n(fleet.bots) })}</span>
      </div>
      <StatusChip tone={s.domains_on ? 'ok' : 'neutral'}>{s.domains_on ? t('Domains on') : t('Domains off')}</StatusChip>
      {owner && <Button variant="secondary" size="sm" icon={Settings2} onClick={onEdit}>{t('Domain settings')}</Button>}
    </Card>
  )
}

// RequestsOut is the platform-wide switch; off, bots reach panels directly.
function RequestsOut({ fleet, owner, reload }: { fleet: EdgeFleet; owner: boolean; reload: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const [busy, setBusy] = useState(false)
  const s = fleet.settings
  const o = fleet.outgoing
  async function change(on: boolean) {
    setBusy(true)
    try {
      await edgesApi.settings({ requests_out_on: on })
      toast('ok', t('Saved'))
      reload()
    } catch (error) {
      fail(error)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card>
      <Switch
        checked={s.requests_out_on}
        disabled={!owner || busy || (!s.requests_out_on && !s.requests_out_ready)}
        onChange={(v) => void change(v)}
        label={t('Requests from edge servers')}
        hint={s.requests_out_ready ? t('Bots reach their owners’ panels through an edge server. They are moved one at a time.') : t('The platform is not set up for this yet.')}
      />
      {(s.requests_out_on || o.through > 0 || o.pending > 0) && (
        <p className="muted small">{t('Through an edge: {through} · waiting to be moved: {pending} · older version, still direct: {old}', { through: n(o.through), pending: n(o.pending), old: n(o.too_old) })}</p>
      )}
    </Card>
  )
}

function bytes(v: number, t: (k: string, p?: Record<string, string | number>) => string): string {
  if (v >= 1 << 30) return t('{n} GB', { n: n(Math.round(v / (1 << 30) * 10) / 10) })
  if (v >= 1 << 20) return t('{n} MB', { n: n(Math.round(v / (1 << 20) * 10) / 10) })
  return t('{n} KB', { n: n(Math.round(v / 1024)) })
}

function EdgeCard({ edge, fleet, owner, reload, onOpen }: { edge: EdgeServer; fleet: EdgeFleet; owner: boolean; reload: () => void; onOpen: (kind: 'rename' | 'remove' | 'command') => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const [busy, setBusy] = useState('')
  const state = states[edge.state]
  const joined = edge.state !== 'waiting'
  async function change(what: string, value: Parameters<typeof edgesApi.update>[1]) {
    setBusy(what)
    try {
      await edgesApi.update(edge.id, value)
      toast('ok', t('Saved'))
      reload()
    } catch (error) {
      fail(error)
    } finally {
      setBusy('')
    }
  }
  // Records that still send people to a server that does not answer.
  const stale = edge.state === 'not_answering' ? fleet.records.filter((r) => r.seen.includes(edge.address)) : []
  return (
    <Card as="article" className={'eg-card is-' + edge.state}>
      <header className="eg-head">
        <div className="eg-title">
          <h2>{edge.name}</h2>
          <span className="muted small">{edge.place && edge.place + ' · '}<bdi dir="ltr">{edge.address}</bdi></span>
        </div>
        <StatusChip tone={state.tone}>{t(state.label)}</StatusChip>
      </header>
      {stale.length > 0 && (
        <Notice tone="error" title={t('Remove these records until it answers again')}>
          <ul className="eg-stale">
            {stale.map((r) => (
              <li key={r.name + r.type}><bdi dir="ltr">{r.name} {r.type} {edge.address}</bdi></li>
            ))}
          </ul>
        </Notice>
      )}
      {joined ? (
        <>
          <dl className="eg-facts">
            <Fact label={t('Last seen')}>{edge.last_seen ? <DateText iso={edge.last_seen} style="relative" /> : '—'}</Fact>
            <Fact label={t('Version')}><bdi dir="ltr">{edge.version || '—'}</bdi></Fact>
            <Fact label={t('Delay')}>{edge.rtt_ms ? t('{n} milliseconds', { n: n(edge.rtt_ms) }) : '—'}</Fact>
            <Fact label={t('Subscriptions today')}>{n(edge.sub_requests)}</Fact>
            <Fact label={t('Traffic today')}>{bytes(edge.sub_bytes, t)}</Fact>
            <Fact label={t('Panel requests')}>{n(edge.panel_requests)}</Fact>
            <Fact label={t('Bots going out here')}>{n(edge.bots)}</Fact>
            <InboxFacts inbox={edge.inbox} />
            {edge.egress_ip && <Fact label={t('Address panels see')}><bdi dir="ltr">{edge.egress_ip}</bdi></Fact>}
          </dl>
          {edge.inbox && (
            <p className="muted small">{t('A payer who closes a gateway’s page before being sent back sends nothing to anybody; the bot keeps such a payment for its owner to check.')}</p>
          )}
          <div className="eg-switches">
            <Switch compact checked={edge.sub_in} disabled={!owner || busy !== ''} onChange={(v) => void change('sub', { sub_in: v })} label={t('Serve subscriptions')} />
            <Switch compact checked={edge.requests_out} disabled={!owner || busy !== ''} onChange={(v) => void change('out', { requests_out: v })} label={t('Send bots’ requests out')} />
          </div>
        </>
      ) : (
        <Join edge={edge} owner={owner} reload={reload} />
      )}
      {owner && (
        <footer className="eg-actions">
          {joined && (
            <>
              <Button size="sm" variant="secondary" icon={edge.paused ? Play : Pause} loading={busy === 'pause'} onClick={() => void change('pause', { paused: !edge.paused })}>{edge.paused ? t('Resume') : t('Pause')}</Button>
              <Button size="sm" variant="secondary" icon={Unplug} loading={busy === 'drain'} onClick={() => void change('drain', { draining: !edge.draining })}>{edge.draining ? t('Stop draining') : t('Drain')}</Button>
              <Button size="sm" variant="ghost" icon={Terminal} onClick={() => onOpen('command')}>{t('Update')}</Button>
            </>
          )}
          <Button size="sm" variant="ghost" icon={Pencil} onClick={() => onOpen('rename')}>{t('Rename')}</Button>
          <Button size="sm" variant="ghost" className="eg-remove" icon={Trash2} onClick={() => onOpen('remove')}>{t('Remove')}</Button>
        </footer>
      )}
    </Card>
  )
}

function Fact({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  )
}

function Command({ command }: { command?: string }) {
  const { t } = useT()
  if (!command) return <Notice tone="warn">{t('The command appears once the image and the email are in the domain settings and the main server has reported its key.')}</Notice>
  return (
    <div className="eg-cmd">
      <div className="eg-cmd-head">
        <span className="muted small">{t('Run this on the new server')}</span>
        <CopyButton value={command} label={t('Copy the command')} />
      </div>
      <pre dir="ltr" tabIndex={0}>{command}</pre>
    </div>
  )
}

// Join is the second half of adding a server: run the command, bring back the code.
function Join({ edge, owner, reload }: { edge: EdgeServer; owner: boolean; reload: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const [code, setCode] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  async function send(event: FormEvent) {
    event.preventDefault()
    if (!code.trim() || busy) return
    setBusy(true)
    setError(null)
    try {
      await edgesApi.join(edge.id, code.trim())
      toast('ok', t('Joined; connecting now'))
      reload()
    } catch (e) {
      setError(t(problem(e)))
    } finally {
      setBusy(false)
    }
  }
  if (!owner) return <p className="muted small">{t('An owner has to finish adding this server.')}</p>
  return (
    <>
      <Command command={edge.command} />
      <form className="eg-join" onSubmit={(e) => void send(e)}>
        <Field label={t('Join code')} hint={t('The line the command prints at the end.')} error={error}>
          <TextInput ltr value={code} autoComplete="off" spellCheck={false} onChange={(e) => setCode(e.target.value)} />
        </Field>
        <Button type="submit" loading={busy} disabled={!code.trim()}>{t('Connect')}</Button>
      </form>
    </>
  )
}

function Records({ records }: { records: EdgeRecord[] }) {
  const { t } = useT()
  const values = (v: string[]) => (v.length ? v.map((x) => <bdi key={x} dir="ltr">{x}</bdi>) : <span className="muted">{t('Nothing')}</span>)
  return (
    <Card className="eg-records">
      <CardHeader title={t('DNS records')} lead={t('Set them as DNS only, without a proxy.')} />
      <table>
        <thead>
          <tr>
            <th>{t('Name')}</th>
            <th>{t('Must exist')}</th>
            <th>{t('The world sees now')}</th>
            <th>{t('Status')}</th>
          </tr>
        </thead>
        <tbody>
          {records.map((r) => (
            <tr key={r.name + r.type}>
              <td data-label={t('Name')}><span><bdi dir="ltr">{r.name}</bdi> <Badge tone="neutral">{r.type}</Badge></span></td>
              <td data-label={t('Must exist')}><span className="eg-values">{values(r.want)}</span></td>
              <td data-label={t('The world sees now')}><span className="eg-values">{values(r.seen)}</span></td>
              <td data-label={t('Status')}><StatusChip tone={recordStates[r.state].tone}>{t(recordStates[r.state].label)}</StatusChip></td>
            </tr>
          ))}
        </tbody>
      </table>
    </Card>
  )
}

const problems: Record<string, string> = {
  edge_invalid: 'Check the fields: a name, and the server’s public IP address.',
  edge_taken: 'This name, address or key is already in use.',
  edge_join_code: 'This is not the join code the command printed.',
  edge_not_drained: 'Drain the server first, or confirm removing it.',
  base_domain: 'This cannot be the base domain: use a domain apart from the panel’s.',
  base_domain_in_use: 'Bots already have addresses on the present domain: confirm the change.',
  edge_not_ready: 'A setting is missing.',
}

function problem(e: unknown): string {
  const reason = (e as { reason?: string }).reason ?? ''
  return problems[reason] ?? 'the platform could not do that'
}

// Form is a dialog with fields; a refusal is shown inside it.
function Form({ title, confirm, danger, disabled, send, onClose, onDone, children }: { title: string; confirm: string; danger?: boolean; disabled?: boolean; send: () => Promise<unknown>; onClose: () => void; onDone: () => void; children: React.ReactNode }) {
  const { t } = useT()
  const toast = useToast()
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  async function submit(event: FormEvent) {
    event.preventDefault()
    if (busy || disabled) return
    setBusy(true)
    setError(null)
    try {
      await send()
      toast('ok', t('Saved'))
      onDone()
      onClose()
    } catch (e) {
      setError(t(problem(e)))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open onClose={() => { if (!busy) onClose() }} title={title} danger={danger} icon={danger ? AlertTriangle : undefined}
      actions={<>
        <Button variant="secondary" disabled={busy} onClick={onClose}>{t('Cancel')}</Button>
        <Button type="submit" form="edge-form" variant={danger ? 'danger-solid' : 'primary'} loading={busy} disabled={disabled}>{confirm}</Button>
      </>}>
      <form id="edge-form" className="eg-form" onSubmit={(e) => void submit(e)}>
        {children}
        {error && <Notice tone="error">{error}</Notice>}
      </form>
    </Dialog>
  )
}

function AddDialog({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const [name, setName] = useState('')
  const [place, setPlace] = useState('')
  const [address, setAddress] = useState('')
  return (
    <Form title={t('Add a server')} confirm={t('Add')} disabled={!name.trim() || !address.trim()} onClose={onClose} onDone={onDone}
      send={() => edgesApi.add({ name: name.trim(), place: place.trim(), address: address.trim() })}>
      <Field label={t('Name')} required><TextInput value={name} maxLength={40} onChange={(e) => setName(e.target.value)} /></Field>
      <Field label={t('Place')} optional><TextInput value={place} maxLength={60} onChange={(e) => setPlace(e.target.value)} /></Field>
      <Field label={t('Public IP address')} hint={t('Of the new edge server, never of the main one.')} required>
        <TextInput ltr value={address} inputMode="decimal" autoComplete="off" onChange={(e) => setAddress(e.target.value)} />
      </Field>
      <p className="muted small">{t('No password or SSH key is asked for.')}</p>
    </Form>
  )
}

function RenameDialog({ edge, onClose, onDone }: { edge: EdgeServer; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const [name, setName] = useState(edge.name)
  const [place, setPlace] = useState(edge.place)
  const [egress, setEgress] = useState(edge.egress_ip ?? '')
  const changed = egress.trim() !== (edge.egress_ip ?? '')
  return (
    <Form title={t('Rename')} confirm={t('Save')} disabled={!name.trim()} onClose={onClose} onDone={onDone} send={() => edgesApi.update(edge.id, { name: name.trim(), place: place.trim(), ...(changed ? { egress_ip: egress.trim() } : {}) })}>
      <Field label={t('Name')} required><TextInput value={name} maxLength={40} onChange={(e) => setName(e.target.value)} /></Field>
      <Field label={t('Place')} optional><TextInput value={place} maxLength={60} onChange={(e) => setPlace(e.target.value)} /></Field>
      <Field label={t('Address panels see')} hint={t('Only when this server sends from another IP than the one above.')} optional>
        <TextInput ltr value={egress} inputMode="decimal" autoComplete="off" onChange={(e) => setEgress(e.target.value)} />
      </Field>
    </Form>
  )
}

function RemoveDialog({ edge, bots, onClose, onDone }: { edge: EdgeServer; bots: number; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const [typed, setTyped] = useState('')
  // A server that was never joined, or is already drained, carries nothing.
  const safe = edge.state === 'waiting' || edge.draining
  return (
    <Form title={t('Remove {name}', { name: edge.name })} confirm={t('Remove')} danger disabled={!safe && typed.trim() !== edge.name} onClose={onClose} onDone={onDone}
      send={() => edgesApi.remove(edge.id, !safe)}>
      {!safe && (
        <>
          <Notice tone="warn">{t('It is still in use: {n} bots have addresses that may lead here. Delete its DNS records first, or drain it.', { n: n(bots) })}</Notice>
          <Field label={t('Type {word} to confirm', { word: edge.name })}>
            <TextInput value={typed} autoComplete="off" onChange={(e) => setTyped(e.target.value)} />
          </Field>
        </>
      )}
      <p className="muted small">{t('Its program keeps running until you delete that server.')}</p>
    </Form>
  )
}

function SettingsDialog({ fleet, onClose, onDone }: { fleet: EdgeFleet; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const s = fleet.settings
  const [domain, setDomain] = useState(s.base_domain)
  const [on, setOn] = useState(s.domains_on)
  const [image, setImage] = useState(s.image)
  const [email, setEmail] = useState(s.acme_email)
  const [agreed, setAgreed] = useState(false)
  // Links customers already hold stop working.
  const breaks = fleet.bots > 0 && s.base_domain !== '' && (domain.trim().toLowerCase() !== s.base_domain || (s.domains_on && !on))
  return (
    <Form title={t('Domain settings')} confirm={t('Save')} disabled={breaks && !agreed} onClose={onClose} onDone={onDone}
      send={() => edgesApi.settings({ base_domain: domain.trim().toLowerCase(), domains_on: on, image: image.trim(), acme_email: email.trim(), confirm: breaks && agreed })}>
      <Field label={t('Bots’ base domain')} hint={t('Each bot gets a subdomain of it.')}>
        <TextInput ltr value={domain} autoComplete="off" spellCheck={false} onChange={(e) => setDomain(e.target.value)} />
      </Field>
      <Switch checked={on} onChange={setOn} label={t('Give bots addresses')} />
      {breaks && (
        <>
          <Notice tone="warn">{t('{n} bots have an address. Subscription links their customers already hold will stop working.', { n: n(fleet.bots) })}</Notice>
          <label className="eg-agree"><input type="checkbox" checked={agreed} onChange={(e) => setAgreed(e.target.checked)} /> {t('I understand; change it')}</label>
        </>
      )}
      <Field label={t('Edge program image')} hint={t('Pinned: name@sha256:… or the loaded image’s id sha256:…')}>
        <TextInput ltr value={image} autoComplete="off" spellCheck={false} onChange={(e) => setImage(e.target.value)} />
      </Field>
      <Field label={t('Email for certificates')}>
        <TextInput ltr type="email" value={email} onChange={(e) => setEmail(e.target.value)} />
      </Field>
    </Form>
  )
}
