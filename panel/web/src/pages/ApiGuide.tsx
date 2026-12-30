import { useCallback, useEffect, useMemo, useState, type ComponentType } from 'react'
import {
  BookOpen, Boxes, ChevronDown, ChevronLeft, ChevronRight, Clapperboard, CloudSun, Coins, Copy, Check, HardDrive, Languages, Newspaper,
  Lock, Play, Search, Send, Smile, Sparkles, Music, ChartLine, KeyRound, type LucideIcon,
} from 'lucide-react'
import { services as svcApi, type SvcDetail, type SvcEndpoint, type SvcKey, type SvcLimits, type SvcSummary } from '../api'
import { useT } from '../i18n'
import { n, useLoad, useMedia, writeClipboard } from '../lib'
import { Badge, Button, Card, EmptyState, ErrorState, Notice, PageHeader, SearchBox, Skeleton, StatusChip, Tabs, TextInput } from '../ui'
import { endpointMethod, endpointUrl, LANG_LABELS, LANGS, prettyJson, prettyText, sampleCode, sampleParams, typedValue, type Lang } from './api-guide-code'
import { TokenCard, useFreshToken } from './api-guide-token'
import '../styles/pages/api-guide.css'

const ICONS: Record<string, LucideIcon> = {
  currency: Coins, weather: CloudSun, news: Newspaper, dictionary: BookOpen, translation: Languages, fortune: Sparkles,
  jokes: Smile, movies: Clapperboard, music: Music, chart: ChartLine, cdn: HardDrive, telegram: Send,
}
const iconOf = (name: string): LucideIcon => ICONS[name] ?? (Boxes as ComponentType as LucideIcon)

// ── query in the hash: #/api-guide?service=currency&tab=keys ───────────────
function readQuery() {
  const p = new URLSearchParams(window.location.hash.split('?')[1] ?? '')
  return { service: p.get('service') ?? '', tab: p.get('tab') === 'api' ? 'api' : 'keys' } as { service: string; tab: 'keys' | 'api' }
}
function useGuideQuery() {
  const [q, setQ] = useState(readQuery)
  useEffect(() => {
    const on = () => setQ(readQuery())
    window.addEventListener('hashchange', on)
    return () => window.removeEventListener('hashchange', on)
  }, [])
  const href = (service: string, tab: string) => '#/api-guide' + (service ? '?service=' + encodeURIComponent(service) + '&tab=' + tab : '')
  const setService = useCallback((s: string) => { window.location.hash = href(s, 'keys').slice(1) }, [])
  const setTab = useCallback((tab: 'keys' | 'api') => {
    const cur = readQuery()
    window.history.replaceState(null, '', href(cur.service, tab))
    setQ({ ...cur, tab })
  }, [])
  return { q, setService, setTab }
}

const norm = (s: string) => s.toLowerCase().replace(/ي/g, 'ی').replace(/ك/g, 'ک')

export function ApiGuidePage() {
  const { t } = useT()
  const [list, reload] = useLoad(svcApi.list, [])
  const { q, setService, setTab } = useGuideQuery()
  const phone = useMedia('(max-width: 959px)')
  const [search, setSearch] = useState('')

  const items: SvcSummary[] = list.state === 'ok' ? list.data.services : []
  const shown = useMemo(() => {
    const s = norm(search)
    return s ? items.filter((x) => norm((x.title ?? '') + ' ' + x.name + ' ' + (x.description ?? '')).includes(s)) : items
  }, [items, search])
  const current = items.find((x) => x.name === q.service) ?? (phone ? undefined : items[0])
  const data = list.state === 'ok' ? list.data : null

  return (
    <div className="api-guide">
      <PageHeader title={t('Services and API')} lead={t('Ready keys for your bot texts, and the full API for your own code.')} />
      <TokenCard enabled={data ? data.tokens_enabled : true} perDay={data?.limits?.requests_per_day} />
      {list.state === 'loading' && <Skeleton.List rows={4} />}
      {list.state === 'error' && <ErrorState error={list.error} onRetry={reload} />}
      {list.state === 'ok' && (items.length === 0 ? (
        <EmptyState icon={Boxes} title={t('No service is available yet')}>{t('When a service is connected to the platform it appears here with its keys.')}</EmptyState>
      ) : (
        <div className={'ag-layout' + (phone && current ? ' ag-detail-only' : '')}>
          {(!phone || !current) && (
            <Card as="section" className="ag-list" aria-label={t('Services')}>
              <SearchBox value={search} onSearch={setSearch} label={t('Search services')} placeholder={t('Search services')} />
              <ul>
                {shown.map((s) => {
                  const Icon = iconOf(s.name)
                  const on = current?.name === s.name
                  return (
                    <li key={s.name}>
                      <a className="ag-item" href={'#/api-guide?service=' + encodeURIComponent(s.name) + '&tab=' + q.tab} aria-current={on ? 'true' : undefined}>
                        <span className="ag-ico"><Icon aria-hidden /></span>
                        <span className="ag-item-text"><strong dir="auto">{s.title || s.name}</strong><bdi dir="ltr" className="mono">{s.name}</bdi>{s.private_only && <Badge tone="warn">{t('Private only')}</Badge>}</span>
                        <span className="ag-count" title={t('{n} keys', { n: n(s.keys_count) })}><KeyRound aria-hidden />{n(s.keys_count)}</span>
                        <ChevronLeft className="ag-go flip-ltr" aria-hidden />
                      </a>
                    </li>
                  )
                })}
                {shown.length === 0 && <li className="ag-none">{t('No service matches this search.')}</li>}
              </ul>
            </Card>
          )}
          {current ? (
            <ServiceDetail key={current.name} summary={current} tab={q.tab} onTab={setTab} base={data?.api_base ?? window.location.origin + '/api/v1'} limits={data?.limits} phone={phone} onBack={() => setService('')} />
          ) : (
            !phone && <EmptyState icon={Search} title={t('Pick a service')} />
          )}
        </div>
      ))}
    </div>
  )
}

function ServiceDetail({ summary, tab, onTab, base, limits, phone, onBack }: { summary: SvcSummary; tab: 'keys' | 'api'; onTab: (t: 'keys' | 'api') => void; base: string; limits?: SvcLimits; phone: boolean; onBack: () => void }) {
  const { t } = useT()
  const [d, reload] = useLoad(() => svcApi.get(summary.name), [summary.name])
  const Icon = iconOf(summary.name)
  return (
    <Card as="section" className="ag-detail">
      {phone && (
        <button type="button" className="ag-back" onClick={onBack}><ChevronRight className="flip-ltr" aria-hidden />{t('All services')}</button>
      )}
      <header className="ag-head">
        <span className="ag-ico lg"><Icon aria-hidden /></span>
        <div>
          <h2 dir="auto">{summary.title || summary.name}</h2>
          {summary.description && <p dir="auto">{summary.description}</p>}
        </div>
        {summary.private_only && <StatusChip tone="warn" icon={Lock}>{t('Private only')}</StatusChip>}
        {summary.state === 'unavailable' && <StatusChip tone="warn">{t('Not reporting now')}</StatusChip>}
      </header>
      <Tabs
        label={t('Service sections')}
        value={tab}
        onChange={(id) => onTab(id as 'keys' | 'api')}
        items={[
          { id: 'keys', label: <>{t('Keys')} <span className="ag-tabn">{n(summary.keys_count)}</span></> },
          { id: 'api', label: <>{t('API')}<span className="ag-tabn">{n((summary.endpoints ?? []).length)}</span></> },
        ]}
      />
      <div role="tabpanel" className="ag-panel">
        {tab === 'keys' && <KeysTab service={summary.name} />}
        {tab === 'api' && (
          d.state === 'loading' ? <Skeleton.List rows={3} />
            : d.state === 'error' ? <ErrorState error={d.error} onRetry={reload} />
            : <ApiTab service={summary.name} detail={d.data} base={base} limits={limits} />
        )}
      </div>
    </Card>
  )
}

// ── keys ───────────────────────────────────────────────────────────────────
function CopyChip({ value, label, children }: { value: string; label: string; children: React.ReactNode }) {
  const { t } = useT()
  const [done, setDone] = useState(false)
  return (
    <button type="button" className={'ag-chip' + (done ? ' done' : '')} aria-label={label} title={label}
      onClick={() => void writeClipboard(value).then((ok) => { setDone(ok); window.setTimeout(() => setDone(false), 1500) })}>
      {children}
      {done ? <Check aria-hidden /> : <Copy aria-hidden />}
      <span className="sr" role="status" aria-live="polite">{done ? t('Copied') : ''}</span>
    </button>
  )
}

function KeysTab({ service }: { service: string }) {
  const { t } = useT()
  const [q, setQ] = useState('')
  const [rows, setRows] = useState<SvcKey[]>([])
  const [more, setMore] = useState(false)
  const [state, setState] = useState<'loading' | 'ok' | 'error'>('loading')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [tick, setTick] = useState(0)

  useEffect(() => {
    let live = true
    setState('loading')
    svcApi.keys(service, q, 0).then(
      (p) => { if (!live) return; setRows(p.keys); setMore(p.next !== null); setState('ok') },
      (e) => { if (live) { setErr(String(e?.message ?? '')); setState('error') } },
    )
    return () => { live = false }
  }, [service, q, tick])

  async function loadMore() {
    setBusy(true)
    try {
      const p = await svcApi.keys(service, q, rows.length)
      setRows((x) => [...x, ...p.keys])
      setMore(p.next !== null)
    } catch { setMore(false) } finally { setBusy(false) }
  }

  return (
    <>
      <ol className="ag-steps" aria-label={t('How to use a key')}>
        <li><b>1</b><span>{t('Copy the key you want')}</span></li>
        <li><b>2</b><span>{t('Paste it into any text of any of your bots')}</span></li>
        <li><b>3</b><span>{t('The bot shows the live value')}</span></li>
      </ol>
      <div className="ag-toolbar"><SearchBox value={q} onSearch={setQ} label={t('Search keys')} placeholder={t('Search keys')} /></div>
      {state === 'loading' && <Skeleton.List rows={5} />}
      {state === 'error' && <ErrorState error={err} onRetry={() => setTick((x) => x + 1)} />}
      {state === 'ok' && (rows.length === 0 ? (
        <EmptyState icon={KeyRound} title={q ? t('No key matches this search.') : t('This service has no ready keys yet.')}>
          {q ? undefined : t('You can still use its API with a token.')}
        </EmptyState>
      ) : (
        <>
          <div className="ag-keys" role="table" aria-label={t('Keys')}>
            <div className="ag-keys-head" role="row"><span role="columnheader">{t('Title')}</span><span role="columnheader">{t('Key')}</span><span role="columnheader">{t('Live value')}</span></div>
            {rows.map((k) => {
              const code = k.placeholder
              const has = k.value !== null && k.value !== ''
              return (
                <div className="ag-key" role="row" key={k.key}>
                  <div className="ag-key-title" role="cell"><strong dir="auto">{k.title || k.key}</strong>{k.help && <small dir="auto">{k.help}</small>}</div>
                  <div role="cell" className="ag-key-code"><CopyChip value={code} label={t('Copy key {key}', { key: code })}><bdi dir="ltr" className="mono">{code}</bdi></CopyChip></div>
                  <div role="cell" className="ag-key-val" data-label={t("Live value")}>
                    {has ? <strong className="ag-val"><bdi>{k.value}</bdi></strong> : <span className="muted">{t('Not available right now')}</span>}
                    
                  </div>
                </div>
              )
            })}
          </div>
          {more && <div className="ag-more"><Button variant="secondary" loading={busy} onClick={() => void loadMore()}>{t('Show more')}</Button></div>}
        </>
      ))}
    </>
  )
}

// ── API ────────────────────────────────────────────────────────────────────
function ApiTab({ service, detail, base, limits }: { service: string; detail: SvcDetail; base: string; limits?: SvcLimits }) {
  const { t } = useT()
  const eps = detail.endpoints ?? []
  const [open, setOpen] = useState<string>(eps[0]?.name ?? '')
  if (!detail.documented || eps.every((e) => !e.documented)) {
    return (
      <Notice tone="info" title={t('This service has no documentation yet')}>
        {t('It is connected to the platform, but its endpoints are not documented here yet, so it cannot be called with a token.')}
        {eps.length > 0 && <ul className="ag-names">{eps.map((x) => <li key={x.name}><bdi dir="ltr" className="mono">{x.name}</bdi></li>)}</ul>}
      </Notice>
    )
  }
  return (
    <>
      <div className="ag-base">
        <span className="muted">{t('Base address')}</span>
        <CopyChip value={base + '/' + service} label={t('Copy base address')}><bdi dir="ltr" className="mono">{base}/{service}</bdi></CopyChip>
        {limits && <span className="muted ag-limit">{t('Limits: {min} per minute per token, {day} per day per account', { min: n(detail.requests_per_minute || limits.requests_per_minute), day: n(limits.requests_per_day) })}</span>}
      </div>
      <div className="ag-eps">
        {eps.map((e) => (
          <Endpoint key={e.name} service={service} e={e} base={base} open={open === e.name} onToggle={() => setOpen(open === e.name ? '' : e.name)} />
        ))}
      </div>
    </>
  )
}

function Endpoint({ service, e, base, open, onToggle }: { service: string; e: SvcEndpoint; base: string; open: boolean; onToggle: () => void }) {
  const { t } = useT()
  const method = endpointMethod(e)
  const fresh = useFreshToken()
  const [lang, setLang] = useState<Lang>('curl')
  const token = fresh?.value ?? 'YOUR_TOKEN'
  const sample = prettyJson(e.sample_response)
  const errs = e.errors ?? []
  const code = sampleCode(lang, base, service, e, token)
  return (
    <section className={'ag-ep' + (open ? ' open' : '')}>
      <button type="button" className="ag-ep-head" aria-expanded={open} onClick={onToggle}>
        <span className={'ag-method ' + method.toLowerCase()}>{method}</span>
        <bdi dir="ltr" className="mono ag-path">{e.path}</bdi>
        <span className="ag-ep-sum" dir="auto">{e.title || e.summary}</span>
        <ChevronDown className="ag-chev" aria-hidden />
      </button>
      {open && (
        <div className="ag-ep-body">
          {e.summary && <p className="ag-ep-lead" dir="auto">{e.summary}</p>}
          <h3>{t('Parameters')}</h3>
          {(e.params ?? []).length === 0 ? <p className="muted small">{t('No parameters needed.')}</p> : (
            <div className="ag-params">
              {(e.params ?? []).map((p) => (
                <div className="ag-param" key={p.name}>
                  <bdi dir="ltr" className="mono ag-pname">{p.name}</bdi>
                  <span className="ag-ptype">{p.type || 'string'}{p.required ? <b>{t('Required')}</b> : <i>{t('Optional')}</i>}</span>
                  <span className="ag-phelp"><span dir="auto">{p.help}</span>
                    {(p.example || p.enum?.length) && <span className="ag-pex">
                      {p.example && <span><em>{t('Example')}</em><bdi dir="ltr" className="mono">{p.example}</bdi></span>}
                      {p.enum && p.enum.length > 0 && <span><em>{t('Allowed values')}</em>{p.enum.map((v) => <bdi key={v} dir="ltr" className="mono">{v}</bdi>)}</span>}
                    </span>}
                  </span>
                </div>
              ))}
            </div>
          )}
          <h3>{t('Code examples')}</h3>
          <div className="ag-code">
            <div className="ag-code-bar">
              <div className="ag-langs" role="group" aria-label={t('Language')}>
                {LANGS.map((l) => <button key={l} type="button" aria-pressed={lang === l} onClick={() => setLang(l)}>{LANG_LABELS[l]}</button>)}
              </div>
              <CodeCopy value={code} />
            </div>
            <pre dir="ltr" tabIndex={0}>{code}</pre>
          </div>
          <p className="muted small">{fresh ? t('The token you just created is already in these examples.') : t('Replace YOUR_TOKEN with one of your tokens.')}</p>
          {sample && (
            <>
              <h3>{t('Sample response')}</h3>
              <pre className="ag-pre" dir="ltr" tabIndex={0}>{sample}</pre>
            </>
          )}
          {errs.length > 0 && (
            <>
              <h3>{t('Errors')}</h3>
              <ul className="ag-errs">{errs.map((r) => <li key={r.status}><b className="mono">{r.status}</b><span dir="auto">{r.meaning}</span></li>)}</ul>
            </>
          )}
          <TryIt service={service} e={e} base={base} />
        </div>
      )}
    </section>
  )
}

function CodeCopy({ value }: { value: string }) {
  const { t } = useT()
  const [done, setDone] = useState(false)
  return (
    <button type="button" className="btn btn-ghost btn-sm" onClick={() => void writeClipboard(value).then((ok) => { setDone(ok); window.setTimeout(() => setDone(false), 1500) })}>
      {done ? <Check aria-hidden size={16} /> : <Copy aria-hidden size={16} />}{done ? t('Copied') : t('Copy')}
    </button>
  )
}

function TryIt({ service, e, base }: { service: string; e: SvcEndpoint; base: string }) {
  const { t } = useT()
  const fresh = useFreshToken()
  const init = useMemo(() => Object.fromEntries((e.params ?? []).map((p) => [p.name, sampleParams(e).find(([k]) => k === p.name)?.[1] ?? p.example ?? ''])), [e])
  const [vals, setVals] = useState<Record<string, string>>(init)
  const [pasted, setPasted] = useState('')
  const [busy, setBusy] = useState(false)
  const [res, setRes] = useState<{ status: number; ms: number; body: string } | { error: string } | null>(null)
  const token = fresh?.value ?? pasted.trim()
  const method = endpointMethod(e)

  async function run() {
    setBusy(true)
    setRes(null)
    const t0 = performance.now()
    try {
      const ps = Object.entries(vals).filter(([, v]) => v.trim() !== '')
      const url = endpointUrl(base, service, e) + (method === 'GET' && ps.length ? '?' + new URLSearchParams(ps).toString() : '')
      const r = await fetch(url, {
        method,
        credentials: 'omit',
        headers: { 'X-API-Key': token, ...(method === 'POST' ? { 'Content-Type': 'application/json' } : {}) },
        body: method === 'POST' ? JSON.stringify(Object.fromEntries(ps.map(([k, v]) => [k, typedValue(e.params.find((p) => p.name === k)?.type ?? 'string', v)]))) : undefined,
        signal: AbortSignal.timeout(8000),
      })
      const text = await r.text()
      setRes({ status: r.status, ms: Math.round(performance.now() - t0), body: prettyText(text) })
    } catch {
      setRes({ error: t('The request did not reach the server. Check the address and your connection.') })
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="ag-try">
      <h3><Play size={15} aria-hidden />{t('Try it')}</h3>
      <div className="ag-try-grid">
        {(e.params ?? []).map((p) => (
          <label key={p.name} className="ag-try-f">
            <span><bdi dir="ltr" className="mono">{p.name}</bdi>{p.required && <b> *</b>}</span>
            <TextInput ltr value={vals[p.name] ?? ''} placeholder={p.example} onChange={(ev) => setVals({ ...vals, [p.name]: ev.target.value })} autoComplete="off" />
          </label>
        ))}
        {fresh ? (
          <p className="ag-try-tok muted small"><KeyRound size={14} aria-hidden />{t('Using the token you just created: {name}', { name: fresh.name })}</p>
        ) : (
          <label className="ag-try-f wide">
            <span>{t('Your API token')}</span>
            <TextInput ltr type="password" value={pasted} placeholder="cb_…" onChange={(ev) => setPasted(ev.target.value)} autoComplete="off" />
            <small className="muted">{t('Used only for this call. It is not saved anywhere.')}</small>
          </label>
        )}
      </div>
      <Button variant="secondary" icon={Play} loading={busy} disabled={!token} disabledReason={!token ? t('Create or paste a token first') : undefined} onClick={() => void run()}>{t('Send request')}</Button>
      {res && ('error' in res ? <Notice tone="error">{res.error}</Notice> : (
        <div className="ag-res" aria-live="polite">
          <div className="ag-res-bar">
            <StatusChip tone={res.status < 300 ? 'ok' : res.status < 500 ? 'warn' : 'danger'}>{res.status}</StatusChip>
            <span className="muted small">{n(res.ms)} ms</span>
          </div>
          <pre className="ag-pre" dir="ltr" tabIndex={0}>{res.body}</pre>
        </div>
      ))}
    </div>
  )
}
