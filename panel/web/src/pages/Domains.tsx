import { useEffect, useRef, useState, type ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import { AlertTriangle, CheckCircle2, Check, ChevronDown, Circle, Clock, Copy, ExternalLink, Globe, Plus, RefreshCw, ShieldCheck, Star, X, XCircle } from 'lucide-react'
import { api, ApiError, type Domain, type DomainState } from '../api'
import { useMe } from '../App'
import { useT } from '../i18n'
import { describe, Link, n, useLoad, when, writeClipboard } from '../lib'
import { Button, Confirm, CopyField, Field, IconButton, LinkButton, Notice, StatusChip, TextInput, type Tone } from '../ui'

// The "Address & domain" section of the bot page: the bot's public address,
// and the customer's own domains with the DNS records they must create.
// creator decides everything (what is allowed, what state a domain is in);
// this only shows it, in plain words, and asks it to check again.

type T = (key: string, params?: Record<string, string | number>) => string

// ── copy ───────────────────────────────────────────────────────────────────

// useCopy returns the copy action and the sentence a polite live region
// should announce. Focus never moves.
function useCopy(t: T): [(text: string, id: string) => void, string, string] {
  const [say, setSay] = useState('')
  const [done, setDone] = useState('')
  const timer = useRef(0)
  useEffect(() => () => window.clearTimeout(timer.current), [])
  function copy(text: string, id: string) {
    void writeClipboard(text).then((ok) => {
      setSay(ok ? t('Copied') : t('Could not copy; select the text and copy it by hand'))
      setDone(ok ? id : '')
      window.clearTimeout(timer.current)
      timer.current = window.setTimeout(() => {
        setSay('')
        setDone('')
      }, 1500)
    })
  }
  return [copy, say, done]
}

// withHost puts a host into a translated sentence as an LTR island.
function withHost(text: string, host: string): ReactNode {
  const [a, b = ''] = text.split('\u0001')
  return (
    <>
      {a}
      <bdi dir="ltr">{host}</bdi>
      {b}
    </>
  )
}
const HOST_MARK = '\u0001'

// ── wording ────────────────────────────────────────────────────────────────

function stateInfo(s: DomainState, t: T): { icon: LucideIcon; cls: Tone; label: string; text: string } {
  switch (s) {
    case 'pending':
      return { icon: Clock, cls: 'warn', label: t('Waiting for DNS'), text: t('Add the two records below at your DNS provider. We check automatically, and you can check now.') }
    case 'verified':
      return { icon: ShieldCheck, cls: 'info', label: t('Ownership confirmed'), text: t('We found the TXT record, so we know the domain is yours. Now point the CNAME at us.') }
    case 'active':
      return { icon: CheckCircle2, cls: 'ok', label: t('Active'), text: t('Active — the bot works with this domain.') }
    case 'dangling':
      return { icon: AlertTriangle, cls: 'danger', label: t('Disconnected'), text: t('DNS no longer points to us. Links on this domain still work for now, but fix the record soon or it will be switched off.') }
    default:
      return { icon: XCircle, cls: 'danger', label: t('Removed'), text: t('This domain was removed.') }
  }
}

const FAILURES = ['txt_missing', 'not_pointing_here', 'cloudflare_proxied', 'resolvers_disagree', 'dns_unreachable', 'never_verified', 'dangling_expired', 'instance_removed']

// failure turns creator's "<code>: <detail>" into what happened and what to do.
// The detail is creator's own English and is never shown.
function failure(raw: string | undefined, t: T): { what: string; todo: string } | null {
  if (!raw) return null
  const code = (raw.split(':')[0] ?? '').trim()
  switch (FAILURES.includes(code) ? code : '') {
    case 'txt_missing':
      return { what: t('We could not find the TXT record yet.'), todo: t('Create the TXT record below, wait a few minutes, then check again.') }
    case 'not_pointing_here':
      return { what: t('The domain does not point to us yet.'), todo: t('Create the CNAME record below (remove any other A or CNAME record on this name), then check again.') }
    case 'cloudflare_proxied':
      return { what: t('Cloudflare’s proxy (the orange cloud) is on for this record, so we cannot see where it points.'), todo: t('In Cloudflare, switch the record to “DNS only” (grey cloud), then check again.') }
    case 'resolvers_disagree':
      return { what: t('Different DNS servers give different answers, so the change is probably still spreading.'), todo: t('Wait a little and check again.') }
    case 'dns_unreachable':
      return { what: t('We could not reach DNS to check.'), todo: t('This is usually temporary. Try again in a few minutes.') }
    case 'never_verified':
      return { what: t('The domain was not confirmed in time.'), todo: t('Create the records and check again. If it keeps failing, remove it and add it again.') }
    case 'dangling_expired':
      return { what: t('The domain stayed disconnected too long and was switched off.'), todo: t('Point DNS back to us, then add the domain again.') }
    case 'instance_removed':
      return { what: t('The bot was removed, so its domains stopped working.'), todo: '' }
    default:
      return { what: t('The last check did not pass.'), todo: t('Check the records below and try again.') }
  }
}

function addError(reason: string, t: T): string {
  switch (reason) {
    case 'invalid_host':
      return t('That does not look like a valid domain name.')
    case 'host_not_allowed':
      return t('This name cannot be used. Platform addresses, wildcards and IP addresses are not accepted.')
    case 'host_taken':
      return t('Another bot already uses this domain.')
    case 'already_added':
      return t('You have already added this domain to this bot.')
    case 'domain_limit':
      return t('This bot has as many domains as it may. Remove one first.')
    case 'unknown_host':
      return t('This domain was not found.')
    case 'plan_no_domains':
      return t('This plan does not include your own domain.')
    default:
      return ''
  }
}

function mainError(reason: string, t: T): string {
  switch (reason) {
    case 'not_active':
      return t('This domain is not active yet, so it cannot be the main address. Finish the DNS records first.')
    case 'unknown_host':
      return t('This domain was not found.')
    case 'plan_no_domains':
      return t('This plan does not include your own domain.')
    default:
      return ''
  }
}

// validate is the same shape check the server does, early: it only says what
// is wrong with what was typed. Whether the name is allowed is creator's call.
function validate(raw: string, t: T): string {
  const v = raw.trim()
  if (!v) return t('Enter a domain name.')
  if (/^[a-z][a-z0-9+.-]*:\/\//i.test(v)) return t('Write only the domain, without http:// or https://.')
  if (/[/?#]/.test(v)) return t('Write only the domain, without a path or extra parts.')
  if (v.includes('*')) return t('Wildcards are not supported; add each name on its own.')
  if (/[\s:@]/.test(v)) return t('Write only the domain: no spaces, port or @.')
  if (!/^[a-z0-9.-]+\.[a-z0-9-]{2,}\.?$/i.test(v) && !/[^\x00-\x7f]/.test(v)) return t('That does not look like a domain name, for example vpn.example.com.')
  return ''
}

const isApexLike = (host: string) => host.split('.').filter(Boolean).length <= 2

// ── section ────────────────────────────────────────────────────────────────

export function DomainsCard({ id, product, publicURL }: { id: string; product: string; publicURL: string }) {
  const { t, tn } = useT()
  const operator = useMe().admin
  const [list, reload, set] = useLoad(() => api.domains(id), [id])
  const [copy, say, done] = useCopy(t)
  const [focusHost, setFocusHost] = useState('')
  const [off, setOff] = useState(false)
  const [adding, setAdding] = useState(false)
  const [mainHost, setMainHost] = useState('') // host the owner is about to make main
  const [mainBusy, setMainBusy] = useState(false)
  const [mainErr, setMainErr] = useState('')
  const [said, setSaid] = useState('')
  const addBtn = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    if (!focusHost || list.state !== 'ok') return
    const el = document.getElementById('domain-' + focusHost)
    if (el) {
      el.focus()
      setFocusHost('')
    }
  }, [focusHost, list])

  const items = list.state === 'ok' ? list.data.items : []
  const def = items.find((d) => d.kind === 'default')
  const custom = items.filter((d) => d.kind === 'custom' && d.state !== 'removed')
  const canon = items.find((d) => d.canonical && d.state !== 'removed')
  const scheme = publicURL.startsWith('http://') ? 'http://' : 'https://'
  const main = canon ? scheme + canon.host : publicURL
  const defURL = def ? scheme + def.host : ''
  const limit = list.state === 'ok' ? list.data.limit : undefined
  const full = limit !== undefined && limit > 0 && custom.length >= limit
  const noPlan = limit === 0
  const mainTarget = mainHost === def?.host ? defURL.replace(/^https?:\/\//, '') : mainHost
  const switchedOff = off || (list.state === 'ok' && !!list.data.domains_disabled)
  // An older creator does not say so; it answers an empty list instead.
  const unavailable = switchedOff || (list.state === 'ok' && list.data.limit === 0 && !def && !publicURL && custom.length === 0)
  const canAdd = list.state === 'ok' && !unavailable && !noPlan

  async function makeMain() {
    const host = mainHost
    setMainBusy(true)
    setMainErr('')
    try {
      await api.makeMainDomain(id, host)
      // every row's "main" flag may change, so take the whole list again
      set(await api.domains(id))
      setMainHost('')
      setSaid(t('{host} is now the main address.', { host }))
    } catch (e) {
      setMainHost('')
      setMainErr(e instanceof ApiError ? mainError(e.reason, t) || t(describe(e)) : t(describe(e)))
    } finally {
      setMainBusy(false)
    }
  }

  function replace(d: Domain) {
    if (list.state !== 'ok') return
    const rest = list.data.items.filter((x) => x.host !== d.host)
    set({ ...list.data, items: d.state === 'removed' ? rest : [...rest, d] })
  }

  return (
    <section className="card span-12 domains" aria-labelledby="domains-h">
      <header className="dm-head">
        <div className="dm-title">
          <h2 id="domains-h">
            <Globe /> {t('Address & domain')}
          </h2>
          <p className="dm-lead">{t('Where people reach this bot on the web, and your own domain if you want one.')}</p>
          {product === 'vpn' && !unavailable && <p className="dm-note">{t('The subscription links your customers get are on this address.')}</p>}
          {list.state === 'ok' && limit !== undefined && !noPlan && !unavailable && (
            <p className="dm-usage" id="dm-usage">
              {tn('{used} of {limit} domain', '{used} of {limit} domains', limit, { used: n(custom.length), limit: n(limit) })}
            </p>
          )}
          {full && !noPlan && (
            <p className="dm-note" id="dm-full">
              {t('You have used all the domains this plan allows. Remove one to add another.')}
            </p>
          )}
        </div>
        {canAdd && (
          <Button
            ref={addBtn}
            variant={adding ? 'secondary' : 'primary'}
            icon={Plus}
            disabled={full}
            aria-expanded={adding}
            aria-controls="dm-add"
            aria-describedby={full ? 'dm-full' : undefined}
            onClick={() => setAdding((v) => !v)}
          >
            {t('Add domain')}
          </Button>
        )}
      </header>
      <div className="sr" role="status" aria-live="polite">
        {say || said}
      </div>

      {list.state === 'loading' && (
        <div className="skeleton-block" aria-busy="true" aria-label={t('Loading')}>
          <div className="skeleton" style={{ width: '60%', height: 22 }} />
          <div className="skeleton" style={{ width: '45%' }} />
          <div className="skeleton" style={{ width: '100%', height: 72 }} />
        </div>
      )}

      {list.state === 'error' && (
        <div>
          <Notice tone="error">{t('Could not load the domains.')} {t(list.error)}</Notice>
          <Button variant="secondary" icon={RefreshCw} onClick={reload}>
            {t('Try again')}
          </Button>
        </div>
      )}

      {list.state === 'ok' && (
        <>
          <div className="dm-main">
            <span className="dm-label">{t('Main address')}</span>
            {main ? (
              <>
                <div className="dm-url">
                  <bdi dir="ltr" className="mono">
                    <span className="dm-scheme">{scheme}</span>
                    <wbr />
                    {main.slice(scheme.length)}
                  </bdi>
                </div>
                <div className="dm-url-actions">
                  <Button variant="secondary" icon={done === 'main' ? Check : Copy} aria-label={t('Copy main address')} onClick={() => copy(main, 'main')}>
                    {t('Copy')}
                  </Button>
                  <LinkButton variant="secondary" icon={ExternalLink} href={main} external>
                    {t('Open')}
                  </LinkButton>
                </div>
                {main === defURL ? (
                  <p className="dm-note">{t('This is the default address. It always works, even without your own domain.')}</p>
                ) : null}
              </>
            ) : (
              <p className="dm-note">{t('This bot has no public web address.')}</p>
            )}
            {defURL && defURL !== main && (
              <div className="dm-default">
                <span className="dm-label">{t('Default address')}</span>
                <bdi dir="ltr" className="mono">
                  {defURL}
                </bdi>
                <span className="dm-default-actions">
                  <IconButton variant="secondary" icon={done === 'default' ? Check : Copy} label={t('Copy default address')} onClick={() => copy(defURL, 'default')} />
                  {def && (
                    <Button variant="secondary" icon={Star} onClick={() => setMainHost(def.host)} disabled={mainBusy}>
                      {t('Make main address')}
                    </Button>
                  )}
                </span>
                <p className="dm-note">{t('Always works, even without your own domain.')}</p>
              </div>
            )}
          </div>

          {mainErr && <Notice tone="error">{mainErr}</Notice>}

          {switchedOff ? (
            <Notice tone="warn">
              {operator ? (
                <>
                  {t('Domains are not switched on yet; add a server under «Edge servers».')}{' '}
                  <Link to="/admin/edges">{t('Edge servers')}</Link>
                </>
              ) : (
                t('The platform operator has not switched domains on yet, so a domain cannot be added here.')
              )}
            </Notice>
          ) : unavailable ? (
            <Notice tone="warn">{t('Custom domains are not available for this bot right now. The default address keeps working.')}</Notice>
          ) : noPlan && custom.length === 0 ? (
            <Notice tone="warn">{t('This plan does not include your own domain. The default address keeps working.')}</Notice>
          ) : (
            <div className="dm-domains">
              {noPlan && <Notice tone="warn">{t('This plan does not include your own domain. The default address keeps working.')}</Notice>}
              {adding && canAdd && (
                <AddPanel
                  id={id}
                  onClose={() => {
                    setAdding(false)
                    addBtn.current?.focus()
                  }}
                  onAdded={(d) => {
                    replace(d)
                    setAdding(false)
                    setFocusHost(d.host)
                  }}
                  onOff={() => {
                    setAdding(false)
                    setOff(true)
                  }}
                />
              )}
              {custom.length === 0 ? (
                !adding && (
                  <div className="dm-empty">
                    <Globe />
                    <strong>{t('You have not added a domain yet')}</strong>
                    <p>{t('With your own domain, links to your bot carry your name, not ours. You can keep the default address too.')}</p>
                    {canAdd && (
                      <Button variant="secondary" icon={Plus} disabled={full} onClick={() => setAdding(true)}>
                        {t('Add domain')}
                      </Button>
                    )}
                  </div>
                )
              ) : (
                <ul className="dm-list">
                  {custom.map((d) => (
                    <li key={d.host}>
                      <DomainRow d={d} id={id} defURL={defURL} onChange={replace} onMain={() => setMainHost(d.host)} mainBusy={mainBusy} />
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}
          <Confirm
            open={mainHost !== ''}
            danger={false}
            title={withHost(t('Make {host} the main address?', { host: HOST_MARK }), mainTarget)}
            body={t('From now on the links this bot hands out will use this address. Links already handed out keep working. The bot restarts and is off for a few seconds.')}
            confirmLabel={mainBusy ? '…' : t('Make main address')}
            onConfirm={makeMain}
            onClose={() => !mainBusy && setMainHost('')}
          />
        </>
      )}
    </section>
  )
}

// ── one domain ─────────────────────────────────────────────────────────────

type StepState = 'done' | 'wait' | 'bad' | 'todo'

function StepIcon({ s }: { s: StepState }) {
  const { t } = useT()
  const label = s === 'done' ? t('Done') : s === 'bad' ? t('Needs attention') : s === 'wait' ? t('Waiting') : t('Not yet')
  const icon = s === 'done' ? <CheckCircle2 /> : s === 'bad' ? <AlertTriangle /> : s === 'wait' ? <Clock /> : <Circle />
  return (
    <span className={'st-icon ' + s}>
      {icon}
      <span className="sr">{label}</span>
    </span>
  )
}

function DomainRow({ d, id, defURL, onChange, onMain, mainBusy }: { d: Domain; id: string; defURL: string; onChange: (d: Domain) => void; onMain: () => void; mainBusy: boolean }) {
  const { t } = useT()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [confirm, setConfirm] = useState(false)
  const [removing, setRemoving] = useState(false)
  const active = d.state === 'active'
  const [open, setOpen] = useState(false)
  const s = stateInfo(d.state, t)
  const code = (d.failure ?? '').split(':')[0]?.trim() ?? ''
  const f = active ? null : failure(d.failure, t)
  const panelId = 'dp-' + d.host

  // which step the failure belongs to; anything else is a short line under the steps
  const inStep1 = code === 'txt_missing'
  const inStep2 = code === 'not_pointing_here' || (d.state === 'dangling' && !f)
  const loose = f && !inStep1 && !inStep2 ? f : null
  const step1: StepState = d.state === 'pending' ? (inStep1 ? 'bad' : 'wait') : 'done'
  const step2: StepState = d.state === 'pending' ? 'todo' : d.state === 'verified' ? (inStep2 ? 'bad' : 'wait') : 'bad'
  const step3: StepState = 'todo'

  async function verify() {
    setBusy(true)
    setErr('')
    try {
      onChange(await api.verifyDomain(id, d.host))
    } catch (e) {
      setErr(e instanceof ApiError && e.reason === 'unknown_host' ? t('This domain was not found.') : t(describe(e)))
    } finally {
      setBusy(false)
    }
  }

  async function remove() {
    setRemoving(true)
    try {
      onChange(await api.removeDomain(id, d.host))
      setConfirm(false)
    } catch (e) {
      setConfirm(false)
      setErr(t(describe(e)))
    } finally {
      setRemoving(false)
    }
  }

  const haveRecords = !!(d.txt_name && d.txt_value && d.target)

  return (
    <article className="dm-row" id={'domain-' + d.host} tabIndex={-1} aria-labelledby={'dh-' + d.host}>
      <div className="dm-row-head">
        <h3 id={'dh-' + d.host} className="dm-host">
          <bdi dir="ltr" className="mono">
            {d.host}
          </bdi>
        </h3>
        <StatusChip tone={s.cls} icon={s.icon}>{s.label}</StatusChip>
        {d.canonical && <StatusChip tone="info" icon={Star}>{t('Main address')}</StatusChip>}
        <span className="dm-row-act">
          {!active && (
            <Button variant="ghost" size="sm" className="dm-toggle" aria-expanded={open} aria-controls={panelId} onClick={() => setOpen((v) => !v)}>
              {open ? t('Hide details') : t('Details')} <ChevronDown className={open ? 'up' : ''} aria-hidden />
            </Button>
          )}
          <Button variant="secondary" size="sm" icon={RefreshCw} onClick={verify} loading={busy}>
            {busy ? t('Checking…') : t('Check again')}
          </Button>
          {active && !d.canonical && (
            <Button variant="secondary" size="sm" icon={Star} onClick={onMain} disabled={mainBusy}>
              {t('Make main address')}
            </Button>
          )}
          <Button variant="danger" size="sm" className="dm-remove" onClick={() => setConfirm(true)}>
            {t('Remove')}
          </Button>
        </span>
      </div>

      {d.preferred && !d.canonical && (
        <p className="dm-warn" role="status">
          <AlertTriangle />
          <span>
            <strong>{t('This is your chosen main address, but it is not active right now.')}</strong> {t('The bot is using the default address for now and will switch back to this one by itself once DNS is fixed.')}
          </span>
        </p>
      )}

      {!active && open && (
        <div className="dm-steps" id={panelId}>
          <ol>
            <li className={'step ' + step1}>
              <StepIcon s={step1} />
              <div className="step-body">
                <p className="step-title">{t('Create the TXT record')}</p>
                {inStep1 && f && <StepFail f={f} />}
                {step1 !== 'done' && haveRecords && (
                  <div className="cf-grid">
                    <CopyField label={t('Name')} value={d.txt_name!} copyLabel={t('Copy TXT name')} />
                    <CopyField label={t('Value')} value={d.txt_value!} copyLabel={t('Copy TXT value')} />
                  </div>
                )}
              </div>
            </li>
            <li className={'step ' + step2}>
              <StepIcon s={step2} />
              <div className="step-body">
                <p className="step-title">{t('Point the domain to us (CNAME)')}</p>
                {d.state === 'dangling' && <p className="step-fail">{f ? f.what + ' ' + f.todo : s.text}</p>}
                {inStep2 && f && d.state !== 'dangling' && <StepFail f={f} />}
                {haveRecords && (
                  <div className="cf-grid">
                    <CopyField label={t('Name')} value={d.host} copyLabel={t('Copy CNAME name')} />
                    <CopyField label={t('Target')} value={d.target!} copyLabel={t('Copy CNAME value')} />
                  </div>
                )}
                {isApexLike(d.host) && <p className="dm-note">{t('Many DNS providers do not allow a CNAME on a root domain like this one. Use their ALIAS or ANAME record, or pick a subdomain such as www.')}</p>}
              </div>
            </li>
            <li className={'step ' + step3}>
              <StepIcon s={step3} />
              <div className="step-body">
                <p className="step-title">{t('HTTPS gets ready')}</p>
                <p className="dm-note">{t('This happens by itself once both records are right.')}</p>
              </div>
            </li>
          </ol>
          {loose && <StepFail f={loose} />}
          <p className="dm-note">{t('DNS changes can take a few minutes, sometimes a few hours, to show up.')}</p>
          {d.checked_at && (
            <p className="dm-time" role="status">
              {t('Last checked')}: {when(d.checked_at)}
            </p>
          )}
        </div>
      )}

      {!open && f && !active && (
        <p className="dm-brief" role="status">
          <AlertTriangle aria-hidden /> <span><strong>{f.what}</strong> {f.todo}</span>
        </p>
      )}
      {err && <Notice tone="error">{err}</Notice>}

      <Confirm
        open={confirm}
        title={withHost(t('Remove {host}?', { host: HOST_MARK }), d.host)}
        body={t('Links that use this domain will stop working. The bot goes back to its default address{def}.', { def: defURL ? ' (' + defURL.replace(/^https?:\/\//, '') + ')' : '' })}
        confirmLabel={removing ? '…' : t('Remove domain')}
        onConfirm={remove}
        onClose={() => setConfirm(false)}
      />
    </article>
  )
}

function StepFail({ f }: { f: { what: string; todo: string } }) {
  return (
    <p className="step-fail" role="status">
      <strong>{f.what}</strong> {f.todo}
    </p>
  )
}

// ── add ────────────────────────────────────────────────────────────────────

function AddPanel({ id, onAdded, onOff, onClose }: { id: string; onAdded: (d: Domain) => void; onOff: () => void; onClose: () => void }) {
  const { t } = useT()
  const [host, setHost] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const input = useRef<HTMLInputElement>(null)

  useEffect(() => input.current?.focus(), [])

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    const bad = validate(host, t)
    setError(bad)
    if (bad) {
      input.current?.focus()
      return
    }
    setBusy(true)
    try {
      const d = await api.addDomain(id, host.trim().toLowerCase())
      setHost('')
      onAdded(d)
    } catch (ex) {
      const reason = ex instanceof ApiError ? ex.reason : ''
      if (reason === 'domains_disabled') {
        onOff()
        return
      }
      setError(addError(reason, t) || t(describe(ex)))
      input.current?.focus()
    } finally {
      setBusy(false)
    }
  }

  return (
    <form id="dm-add" className="dm-add" onSubmit={submit} noValidate onKeyDown={(e) => e.key === 'Escape' && !busy && onClose()}>
      <Field label={t('Domain name')} hint={t('For example vpn.example.com. A subdomain works better than a root domain.')} error={error || null}>
        <TextInput
          ref={input}
          ltr
          inputMode="url"
          autoCapitalize="none"
          autoComplete="off"
          autoCorrect="off"
          spellCheck={false}
          value={host}
          disabled={busy}
          onChange={(e) => {
            setHost(e.target.value)
            if (error) setError('')
          }}
        />
      </Field>
      <div className="dm-add-actions">
        <Button type="submit" icon={Plus} loading={busy}>
          {t('Add domain')}
        </Button>
        <Button variant="secondary" icon={X} onClick={onClose} disabled={busy}>
          {t('Cancel')}
        </Button>
      </div>
    </form>
  )
}
