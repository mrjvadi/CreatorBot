import { useEffect, useRef, useState } from 'react'
import { AlertTriangle, Check, ChevronDown, Minus, PackageCheck, Pause, Play, Plus, RotateCcw, Rocket, X, History as HistoryIcon } from 'lucide-react'
import { adminVersions, ApiError, newIntent, type ItemState, type ProductVersions, type RolloutItem, type VersionInfo, type VersionServer } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { Badge, Button, Confirm, DateText, Dialog, EmptyState, ErrorState, Field, Notice, PageHeader, Select, Skeleton, StatusChip, Switch, Textarea, TextInput, useToast } from '../../ui'
import { FilterChips, useFail, useHashQuery, useLive } from './shared'
import { VersionActions, VersionBadges } from './VersionActions'
import { AutoFixes, KindSelect } from './VersionFixes'
import { ItemChip, KIND_LABEL, MigrationChip, PHASE, Progress, reasonText, RolloutChip, VersionRange } from './versionParts'
import { Progress as Meter } from '../../chart'
import '../../styles/pages/admin.css'
import '../../styles/pages/versions.css'

const reasonOf = (e: unknown) => (e instanceof ApiError ? e.reason : '')
const ver = (v: string | undefined) => (v ? <bdi dir="ltr" className="mono">{v}</bdi> : null)
// Old → new reads in the reader's direction: in Persian the old version sits on the right and the arrow points left.
const range = (a: string | undefined, b: string) => <VersionRange from={a} to={b} />

// ── page ───────────────────────────────────────────────────────────────────

export function AdminVersionsPage() {
  const { t } = useT()
  const [qs, setQs] = useHashQuery()
  const rolloutId = qs.get('rollout') ?? ''
  const [every, setEvery] = useState(30_000)
  const list = useLive(() => adminVersions.list(), [], every)
  // Poll quickly while something is moving, slowly otherwise.
  useEffect(() => {
    const busy = (list.data?.items ?? []).some((p) => p.active_rollout || p.versions.some((v) => (v.servers ?? []).some((s) => s.migration === 'pending' || s.migration === 'running')))
    setEvery(busy ? 5_000 : 30_000)
  }, [list.data])

  if (rolloutId) {
    return (
      <>
        <PageHeader title={t('Updates and versions')} back={undefined} lead={undefined} />
        <div className="vr-back">
          <Button variant="secondary" icon={ChevronDown} onClick={() => setQs({ rollout: null })}>{t('All products')}</Button>
        </div>
        <RolloutPanel id={rolloutId} onChanged={list.reload} />
      </>
    )
  }
  return (
    <>
      <PageHeader title={t('Updates and versions')} lead={t('Which version each product has, how many bots run which, and updating the bots.')} />
      <div className={'vr-page' + (list.refreshing ? ' is-refreshing' : '')} aria-busy={list.refreshing || undefined}>
        {list.loading ? (
          <Skeleton.List rows={3} />
        ) : list.error || !list.data ? (
          <ErrorState error={list.error} onRetry={list.reload} />
        ) : list.data.items.length === 0 ? (
          <EmptyState icon={PackageCheck} title={t('No product is registered')} />
        ) : (
          list.data.items.map((p) => <ProductCard key={p.product} p={p} reload={list.reload} open={(id) => setQs({ rollout: id })} />)
        )}
      </div>
    </>
  )
}

// ── a product ──────────────────────────────────────────────────────────────

function worstMigration(v: VersionInfo): VersionServer['migration'] {
  const ms = (v.servers ?? []).map((s) => s.migration ?? '')
  for (const w of ['failed', 'running', 'pending', 'succeeded'] as const) if (ms.includes(w)) return w
  return ''
}

function ProductCard({ p, reload, open }: { p: ProductVersions; reload: () => void; open: (id: string) => void }) {
  const { t } = useT()
  const [prep, setPrep] = useState<string | null>(null) // version name preselected
  const [start, setStart] = useState(false)
  const released = p.versions.filter((v) => v.released)
  const busy = !!p.active_rollout
  const defaultPrep = (p.versions.find((v) => !v.released) ?? p.versions[0])?.version ?? ''
  return (
    <section className="vr-card" aria-labelledby={'vp-' + p.product}>
      <header className="vr-head">
        <h2 id={'vp-' + p.product} className="vr-title">{p.product_title || p.product}</h2>
        {p.migrates && <Badge tone="neutral">{t('Has a shared database')}</Badge>}
        {p.behind > 0 ? (
          <StatusChip tone="warn" icon={AlertTriangle}>{t('{n} bots are behind', { n: n(p.behind) })}</StatusChip>
        ) : (
          <StatusChip tone="ok" icon={Check}>{t('All bots are up to date')}</StatusChip>
        )}
        <div className="vr-head-actions">
          {p.migrates && <Button variant="secondary" icon={PackageCheck} onClick={() => setPrep(defaultPrep)} disabled={p.versions.length === 0}>{t('Prepare a version')}</Button>}
          <Button icon={Rocket} onClick={() => setStart(true)} disabled={busy || released.length === 0} disabledReason={busy ? t('An update is in progress') : released.length === 0 ? t('No version is released') : undefined}>{t('Start update')}</Button>
        </div>
      </header>

      {p.active_rollout ? (
        <RolloutPanel id={p.active_rollout} onChanged={reload} embedded />
      ) : (
        <p className="muted vr-idle">{t('No update is in progress.')}</p>
      )}

      <AutoFixes p={p} reload={reload} />

      <VersionList p={p} onPrepare={(v) => setPrep(v)} reload={reload} />
      <History product={p.product} open={open} />

      <PrepareDialog p={p} version={prep} onClose={() => setPrep(null)} onDone={() => { setPrep(null); reload() }} />
      <StartDialog p={p} open={start} onClose={() => setStart(false)} onDone={(id) => { setStart(false); reload(); open(id) }} />
    </section>
  )
}

function VersionList({ p, onPrepare, reload }: { p: ProductVersions; onPrepare: (v: string) => void; reload: () => void }) {
  const { t } = useT()
  if (p.versions.length === 0) return <p className="muted">{t('This product has no versions yet.')}</p>
  return (
    <ul className="vr-versions" aria-label={t('Versions of {p}', { p: p.product_title || p.product })}>
      {p.versions.map((v) => {
        const w = worstMigration(v)
        const failed = (v.servers ?? []).filter((s) => s.migration === 'failed')
        return (
          <li key={v.id} className="vr-ver">
            <div className="vr-ver-main">
              <span className="vr-ver-name">{ver(v.version)}</span>
              {v.latest && <Badge tone="ok">{t('Latest')}</Badge>}
              <VersionBadges v={v} />
              <span className="vr-ver-n"><DateText iso={v.created_at} /></span>
              <span className="vr-ver-n">{Array.isArray(v.plans) ? t('{n} plans', { n: n(v.plans.length) }) : t('Unavailable')}</span>
              <span className="vr-ver-n">
                {t('{run} of {total} bots healthy', { run: n(v.running), total: n(v.instances) })}
                {v.instances > 0 && <Meter size="sm" value={v.running} max={v.instances} tone="ok" ariaLabel={t('{run} of {total} bots healthy', { run: n(v.running), total: n(v.instances) })} />}
              </span>
              {p.migrates && (
                <span className="vr-ver-mig">
                  <span className="muted small">{t('Database migration')}</span> <MigrationChip m={w} />
                </span>
              )}
            </div>
            {v.state === 'withdrawn' && <p className="muted small">{t('Set aside: {r}', { r: v.withdrawn_reason ?? '' })}</p>}
            <KindSelect v={v} reload={reload} />
            <VersionActions p={p} v={v} reload={reload} />
            {v.rollback_floor && <p className="muted small">{t('Cannot go back past {v}', { v: v.rollback_floor })}</p>}
            {!v.released && w !== 'succeeded' && p.migrates && (
              <p className="muted small vr-ver-note">{t('This version cannot be released or linked to a plan until the migration has succeeded on every server.')}</p>
            )}
            {failed.length > 0 && (
              <Notice tone="error" title={t('The migration failed')} action={<Button size="sm" variant="secondary" icon={RotateCcw} onClick={() => onPrepare(v.version)}>{t('Try again')}</Button>}>
                {failed.map((s) => (
                  <span key={s.server} className="vr-fail-line"><bdi dir="ltr" className="mono">{s.server}</bdi>: {reasonText(t, s.reason) || t('The reason is not known; check the agent log.')}</span>
                ))}
              </Notice>
            )}
            {(v.servers?.length ?? 0) > 0 && (
              <details className="vr-servers">
                <summary>{t('Servers ({n})', { n: n(v.servers!.length) })}</summary>
                <ul>
                  {v.servers!.map((s) => (
                    <li key={s.server}>
                      <bdi dir="ltr" className="mono">{s.server}</bdi>
                      {s.has_image ? <StatusChip tone="ok" icon={Check}>{t('Has the image')}</StatusChip> : <StatusChip tone="warn" icon={AlertTriangle}>{t('No image')}</StatusChip>}
                      {p.migrates && <MigrationChip m={s.migration} />}
                    </li>
                  ))}
                </ul>
              </details>
            )}
          </li>
        )
      })}
    </ul>
  )
}

// ── prepare ────────────────────────────────────────────────────────────────

function PrepareDialog({ p, version, onClose, onDone }: { p: ProductVersions; version: string | null; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const [v, setV] = useState('')
  const [err, setErr] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (version !== null) {
      setV(version)
      setErr(null)
    }
  }, [version])
  async function go() {
    if (!v) {
      setErr(t('Choose a version'))
      return
    }
    setBusy(true)
    try {
      await adminVersions.prepare(p.product, v)
      toast('ok', t('Preparation started'))
      onDone()
    } catch (e) {
      const r = reasonText(t, reasonOf(e))
      if (reasonOf(e) && r !== t('The reason is not known; check the agent log.')) setErr(r)
      else fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog
      open={version !== null}
      onClose={onClose}
      title={t('Prepare a version of {p}', { p: p.product_title || p.product })}
      icon={PackageCheck}
      actions={
        <>
          <Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button>
          <Button loading={busy} onClick={() => void go()}>{t('Prepare')}</Button>
        </>
      }
    >
      <div className="stack-sm">
        <p>{t('The database migration runs on the servers that host this product. Running it again is harmless.')}</p>
        <Field label={t('Version')} required error={err}>
          <Select data-initial="" value={v} onChange={(e) => setV(e.target.value)}>
            {p.versions.map((x) => (
              <option key={x.id} value={x.version}>{x.version}{x.released ? '' : ' · ' + t('Draft')}</option>
            ))}
          </Select>
        </Field>
      </div>
    </Dialog>
  )
}

// ── start ──────────────────────────────────────────────────────────────────

function StartDialog({ p, open, onClose, onDone }: { p: ProductVersions; open: boolean; onClose: () => void; onDone: (id: string) => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const released = p.versions.filter((v) => v.released)
  const [to, setTo] = useState('')
  const [from, setFrom] = useState('')
  const [batch, setBatch] = useState('1')
  const [grace, setGrace] = useState(true)
  const [err, setErr] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const intent = useRef('')
  useEffect(() => {
    if (open) {
      setTo((released.find((v) => v.latest) ?? released[0])?.version ?? '')
      setFrom('')
      setBatch('1')
      setGrace(true)
      setErr(null)
      intent.current = newIntent()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])
  const num = Number(batch)
  const batchBad = !/^\d+$/.test(batch.trim()) || num < 1 || num > 50
  const step = (d: number) => setBatch(String(Math.min(50, Math.max(1, (Number.isFinite(num) ? num : 1) + d))))
  async function go() {
    if (!to) return setErr(t('Choose the target version'))
    if (batchBad) return setErr(t('Batch size: a number from 1 to 50'))
    if (from && from === to) return setErr(t('The two versions are the same'))
    setBusy(true)
    setErr(null)
    try {
      const r = await adminVersions.start({ product: p.product, from_version: from || undefined, to_version: to, batch_size: num, include_grace: grace, intent: intent.current })
      toast('ok', t('The update has started'))
      onDone(r.id)
    } catch (e) {
      const r = reasonOf(e)
      if (r) setErr(reasonText(t, r))
      else fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={t('Start updating {p}', { p: p.product_title || p.product })}
      icon={Rocket}
      actions={
        <>
          <Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button>
          <Button loading={busy} onClick={() => void go()}>{t('Start update')}</Button>
        </>
      }
    >
      <form className="stack-sm" onSubmit={(e) => { e.preventDefault(); void go() }}>
        {err && <Notice tone="error">{err}</Notice>}
        <Field label={t('To version')} required>
          <Select data-initial="" value={to} onChange={(e) => setTo(e.target.value)}>
            {released.map((v) => (
              <option key={v.id} value={v.version}>{v.version}{v.latest ? ' · ' + t('Latest') : ''}</option>
            ))}
          </Select>
        </Field>
        <Field label={t('From version')} hint={t('If the target was registered earlier than the others, name the version to update from.')}>
          <Select value={from} onChange={(e) => setFrom(e.target.value)}>
            <option value="">{t('Any older version')}</option>
            {p.versions.filter((v) => v.version !== to).map((v) => (
              <option key={v.id} value={v.version}>{v.version}</option>
            ))}
          </Select>
        </Field>
        <Field label={t('Bots at a time')} hint={t('Use 1 for a risky version or a database change. If the version is bad, this many bots are down before the update stops itself.')} error={batchBad ? t('Batch size: a number from 1 to 50') : null}>
          <div className="stepper">
            <Button variant="secondary" aria-label={t('Fewer')} onClick={() => step(-1)} icon={Minus} />
            <TextInput ltr inputMode="numeric" value={batch} onChange={(e) => setBatch(e.target.value)} />
            <Button variant="secondary" aria-label={t('More')} onClick={() => step(1)} icon={Plus} />
          </div>
        </Field>
        {!batchBad && num > 1 && <Notice tone="warn">{t('With {n} at a time, {n} bots can be down together if the version is bad. 1 is the safe choice.', { n: n(num) })}</Notice>}
        <Switch checked={grace} onChange={setGrace} label={t('Include bots in their renewal grace period')} hint={t('Bots that are stopped are never started by an update.')} />
        <p className="muted small">{t('Bots to update are counted when the update starts.')} {p.behind > 0 && !from ? t('About {n} are behind now.', { n: n(p.behind) }) : ''}</p>
      </form>
    </Dialog>
  )
}

// ── history ────────────────────────────────────────────────────────────────

function History({ product, open }: { product: string; open: (id: string) => void }) {
  const { t } = useT()
  const [shown, setShown] = useState(false)
  return (
    <details className="vr-history" onToggle={(e) => setShown((e.currentTarget as HTMLDetailsElement).open)}>
      <summary><HistoryIcon aria-hidden /> {t('History')}</summary>
      {shown && <HistoryRows product={product} open={open} />}
    </details>
  )
}

function HistoryRows({ product, open }: { product: string; open: (id: string) => void }) {
  const { t } = useT()
  const l = useLive(() => adminVersions.rollouts({ product, limit: 20 }), [product], 30_000)
  if (l.loading) return <Skeleton.List rows={2} />
  if (l.error || !l.data) return <ErrorState error={l.error} onRetry={l.reload} />
  if (l.data.items.length === 0) return <p className="muted">{t('No updates yet.')}</p>
  return (
    <ul className="vr-hist-rows">
      {l.data.items.map((r) => (
        <li key={r.id}>
          <button type="button" className="vr-hist-btn" onClick={() => open(r.id)}>
            <span className="vr-hist-v">{range(r.from_version, r.to_version)}</span>
            <span className="muted small">{t(KIND_LABEL[r.kind] ?? 'One bot')}</span>
            <RolloutChip r={r} />
            <span className="muted small">{t('{done} of {total}', { done: n(r.counts.done), total: n(r.counts.total) })}</span>
            <span className="muted small"><DateText iso={r.created_at} style="relative" /></span>
          </button>
        </li>
      ))}
    </ul>
  )
}

// ── one rollout, live ──────────────────────────────────────────────────────

type Act = 'pause' | 'resume' | 'abort'

export function RolloutPanel({ id, onChanged, embedded }: { id: string; onChanged: () => void; embedded?: boolean }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const [filter, setFilter] = useState('')
  const [every, setEvery] = useState(4_000)
  const [pages, setPages] = useState(1)
  const d = useLive(() => adminVersions.rollout(id, filter, 100 * pages), [id, filter, pages], every)
  const r = d.data?.rollout
  useEffect(() => {
    if (r) setEvery(r.state === 'running' || r.state === 'paused' ? 4_000 : 30_000)
  }, [r?.state])
  const [act, setAct] = useState<Act | null>(null)
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState<string | null>(null)
  const retryIntent = useRef<Record<string, string>>({})
  const [retrying, setRetrying] = useState<string | null>(null)

  async function doAct() {
    if (!act) return
    setBusy(true)
    try {
      await adminVersions.act(id, act, note.trim())
      toast('ok', act === 'pause' ? t('The update is paused') : act === 'resume' ? t('The update continues') : t('The update was cancelled'))
      setAct(null)
      setNote('')
      d.reload()
      onChanged()
    } catch (e) {
      const k = reasonOf(e)
      if (k) {
        setNotice(reasonText(t, k))
        setAct(null)
        d.reload()
        onChanged()
      } else fail(e)
    } finally {
      setBusy(false)
    }
  }

  async function retry(it: RolloutItem) {
    const key = it.instance
    retryIntent.current[key] ??= newIntent()
    setRetrying(key)
    try {
      await adminVersions.upgrade(it.instance, it.to_version, retryIntent.current[key]!)
      delete retryIntent.current[key]
      toast('ok', t('The update of this bot has started'))
      d.reload()
    } catch (e) {
      const k = reasonOf(e)
      if (k) setNotice(reasonText(t, k))
      else fail(e)
    } finally {
      setRetrying(null)
    }
  }

  if (d.loading) return <Skeleton.List rows={3} />
  if (d.error || !d.data || !r) return <ErrorState error={d.error} onRetry={d.reload} />
  const finished = r.state === 'completed' || r.state === 'aborted' || r.state === 'stopped'
  const c = r.counts
  const chips = [{ id: '', label: t('All') }].concat(
    (['failed', 'rolled_back', 'upgrading', 'pending', 'done', 'skipped'] as ItemState[]).filter((s) => c[s] > 0).map((s) => ({ id: s, count: c[s], label: t(({ failed: 'Failed', rolled_back: 'Rolled back', upgrading: 'Updating', pending: 'Queued', done: 'Done', skipped: 'Set aside' } as Record<string, string>)[s]!) })),
  )
  const first = (d.data.items.find((i) => i.state === 'failed' || i.state === 'rolled_back')) ?? null
  return (
    <div className={'vr-rollout' + (embedded ? ' vr-embedded' : '') + (d.refreshing ? ' is-refreshing' : '')} aria-busy={d.refreshing || undefined}>
      <div className="vr-r-head">
        <h3 className="vr-r-title">{r.from_version ? range(r.from_version, r.to_version) : <VersionRange from={t('Any older version')} to={r.to_version} plain />}</h3>
        <RolloutChip r={r} />
        <span className="muted small">{t(KIND_LABEL[r.kind] ?? 'One bot')} · {t('{n} at a time', { n: n(r.batch_size) })}{r.include_grace ? ' · ' + t('with grace-period bots') : ''}</span>
        <span className="muted small vr-r-by">{t('Started by')} <bdi dir="ltr">{r.created_by.replace(/^user:/, '')}</bdi> · <DateText iso={r.created_at} style="relative" /></span>
      </div>

      {notice && <Notice tone="warn" onDismiss={() => setNotice(null)}>{notice}</Notice>}

      {r.state === 'paused' && r.paused_by === 'failure' && (
        <Notice tone="warn" title={t('The update stopped')}>
          <p>{r.pause_note ? t('First problem: {note}', { note: pauseNote(t, r.pause_note) }) : first ? t('First problem: {note}', { note: `${first.title || '@' + first.username} — ${reasonText(t, first.reason)}` }) : ''}</p>
          <p>{t('The other bots were not touched. Look into it, then continue or cancel.')}</p>
        </Notice>
      )}
      {r.state === 'paused' && r.paused_by !== 'failure' && (
        <Notice tone="info">{t('Paused by an operator.')}{r.pause_note ? ' ' + r.pause_note : ''}</Notice>
      )}
      {r.state === 'stopped' && <Notice tone="error" title={t('The update ended with errors')}>{t('Some bots could not be updated. Open the failed ones below and retry them.')}</Notice>}

      <Progress c={c} />

      {!finished && (
        <div className="vr-actions">
          {r.state === 'running' && <Button variant="secondary" icon={Pause} onClick={() => setAct('pause')}>{t('Pause')}</Button>}
          {r.state === 'paused' && <Button icon={Play} onClick={() => setAct('resume')}>{t('Resume')}</Button>}
          <Button variant="danger" icon={X} onClick={() => setAct('abort')}>{t('Cancel the update')}</Button>
        </div>
      )}

      {chips.length > 2 && <FilterChips label={t('Filter bots by status')} items={chips} value={filter} onChange={(x) => { setFilter(x); setPages(1) }} />}
      {d.data.items.length === 0 ? (
        <p className="muted">{t('No bots here.')}</p>
      ) : (
        <ul className="vr-items">
          {d.data.items.map((it) => (
            <li key={it.instance} className={'vr-item vr-item-' + it.state}>
              <div className="vr-item-top">
                <span className="vr-item-name">{it.title || '@' + it.username}</span>
                <ItemChip s={it.state} />
              </div>
              <div className="vr-item-meta muted small">
                {it.username && <bdi dir="ltr">@{it.username}</bdi>}
                {it.server && <bdi dir="ltr" className="mono">{it.server}</bdi>}
                <span>{range(it.from_version, it.to_version)}</span>
              </div>
              {it.state === 'upgrading' && it.phase && <p className="vr-phase" role="status">{t(PHASE[it.phase] ?? 'Updating…')}</p>}
              {it.reason && (it.state !== 'done') && <p className="vr-reason">{reasonText(t, it.reason)}</p>}
              {(it.state === 'failed' || it.state === 'rolled_back') && (
                <Button size="sm" variant="secondary" icon={RotateCcw} loading={retrying === it.instance} onClick={() => void retry(it)}>{t('Try this bot again')}</Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {d.data.items_total > d.data.items.length && (
        <div className="vr-more"><Button variant="secondary" onClick={() => setPages((x) => x + 1)}>{t('Show more')}</Button></div>
      )}

      <Confirm
        open={act !== null}
        onClose={() => setAct(null)}
        onConfirm={() => void doAct()}
        busy={busy}
        danger={act === 'abort'}
        title={act === 'pause' ? t('Pause the update?') : act === 'resume' ? t('Continue the update?') : t('Cancel the update?')}
        consequence={
          act === 'pause' ? t('Bots that are being updated right now finish; no new bot is started.')
          : act === 'resume' ? t('The update continues with the next bot.')
          : t('Bots waiting in the queue are set aside and this cannot be undone. Bots being updated right now finish.')
        }
        confirmLabel={act === 'pause' ? t('Pause') : act === 'resume' ? t('Resume') : t('Cancel the update')}
        body={act !== 'resume' ? (
          <Field label={t('Note')} optional>
            <Textarea rows={2} maxLength={200} value={note} onChange={(e) => setNote(e.target.value)} />
          </Field>
        ) : undefined}
      />
    </div>
  )
}

// pause_note is "<instance>: <reason>".
function pauseNote(t: (k: string) => string, note: string): string {
  const i = note.lastIndexOf(': ')
  if (i < 0) return note
  return `${note.slice(0, i)} — ${reasonText(t, note.slice(i + 2)) || note.slice(i + 2)}`
}
