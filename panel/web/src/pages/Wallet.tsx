import { useEffect, useMemo, useRef, useState } from 'react'
import { ArrowDownLeft, ArrowUpRight, CheckCircle2, Clock, Download, ExternalLink, Plus, Wallet as WalletIcon, XCircle, type LucideIcon } from 'lucide-react'
import { api, type Config, type StatementEntry, type Topup, type Wallet } from '../api'
import { useT } from '../i18n'
import { n, toMinor, useLoad } from '../lib'
import { Button, CopyField, DateText, EmptyState, ErrorState, Field, LinkButton, MoneyText, Notice, PageHeader, Skeleton, StatusChip, Tabs, TextInput, useToast } from '../ui'
import { plainAmount, useApiError, useBotLinks, useLive, useNoteText } from './customer'
import { entryLabel } from '../ledger'

export function WalletPage() {
  const { t } = useT()
  const [w, reload] = useLive(() => api.wallet(), [])
  const [cfg] = useLoad<Config>(() => api.config(), [])
  // The statement is an extra: if the wallet cannot answer, the page is the same without it.
  const [s] = useLive(() => api.walletStatement(50), [])
  const back = new URLSearchParams(window.location.hash.split('?')[1] ?? '').get('return')
  const header = <PageHeader title={t('Wallet')} back={back === '/new' ? { to: '/new', label: t('New bot') } : undefined} />
  if (w.state === 'loading')
    return (
      <>
        {header}
        <Skeleton.Page />
      </>
    )
  if (w.state === 'error')
    return (
      <>
        {header}
        <ErrorState title={t('The wallet could not be loaded')} error={w.error} onRetry={reload} />
      </>
    )
  return (
    <>
      {header}
      <View w={w.data} entries={s.state === 'ok' ? (s.data.entries ?? []) : []} address={cfg.state === 'ok' ? (cfg.data.ton_deposit_address ?? '') : null} reload={reload} />
    </>
  )
}

// ── activity model ─────────────────────────────────────────────────────────

const CHARGE = new Set(['topup', 'deposit', 'manual_credit', 'credit.grant'])
const SPEND = new Set(['hold.place', 'hold.capture', 'purchase', 'hold.release', 'payment', 'ads_budget', 'ads_refund', 'ads_payout', 'creator.refund', 'refund', 'renewal'])

type Item = { key: string; at: string; group: 'charge' | 'spend' | 'other'; topup?: Topup; entry?: StatementEntry }
type Tab = 'all' | 'charge' | 'spend'

const stateRank = (x: Topup) => (x.state === 'pending' || x.state === 'crediting' ? 0 : 1)

function buildItems(topups: Topup[], entries: StatementEntry[]): Item[] {
  const items: Item[] = topups.map((x) => ({ key: 't' + x.id, at: x.created_at, group: 'charge', topup: x }))
  // An approved top-up already appears as its request above, so its ledger twin
  // is skipped. One request hides at most one entry of the same amount posted
  // around its decision; money with no matching request always stays visible.
  const twins = topups.filter((x) => x.state === 'approved')
  for (const e of entries) {
    if (e.reason === 'topup') {
      const i = twins.findIndex((x) => x.amount.asset === e.amount.asset && String(x.amount.minor) === e.amount.minor && Math.abs(+new Date(x.decided_at) - +new Date(e.at)) < 60 * 60_000)
      if (i >= 0) {
        twins.splice(i, 1)
        continue
      }
    }
    const incoming = !e.amount.minor.startsWith('-')
    const group = CHARGE.has(e.reason) || (e.reason === 'p2p' && incoming) ? 'charge' : SPEND.has(e.reason) || e.reason === 'p2p' || !incoming ? 'spend' : 'other'
    items.push({ key: 'e' + e.seq, at: e.at, group, entry: e })
  }
  return items.sort((a, b) => {
    const ra = a.topup ? stateRank(a.topup) : 1
    const rb = b.topup ? stateRank(b.topup) : 1
    return ra - rb || +new Date(b.at) - +new Date(a.at)
  })
}

function csvCell(v: string): string {
  const safe = /^[=+@]/.test(v) ? "'" + v : v
  return '"' + safe.replace(/"/g, '""') + '"'
}

function View({ w, entries, address, reload }: { w: Wallet; entries: StatementEntry[]; address: string | null; reload: () => void }) {
  const { t } = useT()
  const [formOpen, setFormOpen] = useState(false)
  const [highlight, setHighlight] = useState<number | null>(null)
  const [prefill, setPrefill] = useState('')
  const formRef = useRef<HTMLDivElement>(null)
  const spend = w.balance.spendable
  const asset = spend.asset || w.balance.per_asset[0]?.asset || 'TON'
  const credit = w.balance.per_asset.find((a) => a.asset === 'CREDIT' && a.minor !== '0' && a.minor !== '')
  const others = w.balance.per_asset.filter((a) => a.asset !== asset && a.asset !== 'CREDIT' && a.minor !== '0' && a.minor !== '')
  const links = useBotLinks()
  const open = () => {
    setFormOpen(true)
    window.setTimeout(() => formRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' }), 50)
  }
  return (
    <div className="wl">
      <section className="hero wl-hero" aria-labelledby="bal-h">
        <div className="hero-label" id="bal-h"><WalletIcon aria-hidden />{t('Spendable balance')}</div>
        <div className="hero-bal"><MoneyText minor={spend.minor || '0'} asset={asset} /></div>
        {(credit || others.length > 0) && (
          <div className="hero-sub wl-extra">
            {credit && (
              <span>{t('Internal credit')} <MoneyText minor={credit.minor} asset={credit.asset} /></span>
            )}
            {others.map((a) => (
              <span key={a.asset}><MoneyText minor={a.minor} asset={a.asset} /></span>
            ))}
          </div>
        )}
        <div className="hero-actions">
          <Button icon={Plus} variant="secondary" className="btn-hero wl-open" onClick={open}>{t('Top up')}</Button>
          {links.wallet('topup') && (
            <LinkButton href={links.wallet('topup')} external variant="secondary" icon={ExternalLink} className="btn-hero-ghost">
              {t('Top up in the wallet bot')}
            </LinkButton>
          )}
        </div>
        <p className="hero-sub wl-note">
          {links.wallet() ? (
            <a href={links.wallet()} target="_blank" rel="noreferrer noopener">{t('Transfers and withdrawals are in the wallet bot')}</a>
          ) : (
            t('Transfers and withdrawals are in the wallet bot')
          )}
        </p>
      </section>

      <Activity
        topups={w.topups}
        entries={entries}
        address={address}
        highlight={highlight}
        onAgain={(x) => {
          setPrefill(plainAmount(x.amount.minor))
          open()
        }}
        onTopup={open}
      />

      <div ref={formRef} className={'wl-form' + (formOpen ? ' open' : '')}>
        <TopupForm
          address={address}
          prefill={prefill}
          onCreated={(id) => {
            setHighlight(id)
            reload()
          }}
        />
      </div>
    </div>
  )
}

// ── activity (top-up requests and the statement in one list) ───────────────

function Activity({ topups, entries, address, highlight, onAgain, onTopup }: { topups: Topup[]; entries: StatementEntry[]; address: string | null; highlight: number | null; onAgain: (x: Topup) => void; onTopup: () => void }) {
  const { t } = useT()
  const noteText = useNoteText()
  const [tab, setTab] = useState<Tab>('all')
  const all = useMemo(() => buildItems(topups, entries), [topups, entries])
  const rows = tab === 'all' ? all : all.filter((i) => i.group === tab)
  const count = (g: Tab) => (g === 'all' ? all.length : all.filter((i) => i.group === g).length)

  function exportCsv() {
    const lines = [[t('Date'), t('Description'), t('Status'), t('Amount'), t('Asset'), t('Reference')].map(csvCell).join(',')]
    for (const i of rows) {
      if (i.topup) {
        const x = i.topup
        const status = x.state === 'approved' ? t('Approved') : x.state === 'rejected' ? t('Rejected') : x.state === 'crediting' ? t('Crediting') : t('Awaiting payment')
        lines.push([new Date(x.created_at).toISOString(), t('Wallet top-up'), status, plainAmount(x.amount.minor), x.amount.asset, x.memo].map(csvCell).join(','))
      } else if (i.entry) {
        const e = i.entry
        const out = e.amount.minor.startsWith('-')
        lines.push([new Date(e.at).toISOString(), entryLabel(e, t), out ? t('Spent') : t('Received'), (out ? '-' : '') + plainAmount(e.amount.minor.replace(/^-/, '')), e.amount.asset, e.counterparty ?? ''].map(csvCell).join(','))
      }
    }
    const url = URL.createObjectURL(new Blob(['﻿' + lines.join('\r\n')], { type: 'text/csv;charset=utf-8' }))
    const a = document.createElement('a')
    a.href = url
    a.download = 'wallet-activity.csv'
    document.body.appendChild(a)
    a.click()
    a.remove()
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  }

  return (
    <section className="card pad-0 wl-act" aria-labelledby="act-h">
      <div className="wl-act-head">
        <h2 id="act-h">{t('Activity')}</h2>
        <Button variant="ghost" size="sm" icon={Download} disabled={rows.length === 0} onClick={exportCsv}>{t('Export CSV')}</Button>
      </div>
      <Tabs
        label={t('Activity')}
        value={tab}
        onChange={(id) => setTab(id as Tab)}
        items={[
          { id: 'all', label: <>{t('All')} <span className="wl-count">{n(count('all'))}</span></> },
          { id: 'charge', label: <>{t('Top-ups')} <span className="wl-count">{n(count('charge'))}</span></> },
          { id: 'spend', label: <>{t('Purchases')} <span className="wl-count">{n(count('spend'))}</span></> },
        ]}
      />
      {rows.length === 0 ? (
        all.length === 0 ? (
          <EmptyState icon={WalletIcon} title={t('No top-up requests yet')} action={<Button variant="secondary" onClick={onTopup}>{t('Top up')}</Button>}>
            {t('When you ask for a top-up it shows up here with its status.')}
          </EmptyState>
        ) : (
          <p className="muted wl-none">{t('Nothing in this tab yet.')}</p>
        )
      ) : (
        <ul className="wl-list">
          {rows.map((i) =>
            i.topup ? (
              <TopupRow key={i.key} x={i.topup} address={address} hot={highlight === i.topup.id} noteText={noteText} onAgain={() => onAgain(i.topup!)} />
            ) : (
              <EntryRow key={i.key} e={i.entry!} />
            ),
          )}
        </ul>
      )}
    </section>
  )
}

function Row({ icon: Icon, tone, title, meta, end, children, hot, rowRef }: { icon: LucideIcon; tone: 'in' | 'out' | 'wait' | 'bad'; title: string; meta: React.ReactNode; end: React.ReactNode; children?: React.ReactNode; hot?: boolean; rowRef?: React.Ref<HTMLLIElement> }) {
  return (
    <li ref={rowRef} className={'wl-row' + (hot ? ' hot' : '')}>
      <span className={'wl-ico ' + tone}><Icon aria-hidden /></span>
      <div className="wl-main">
        <strong className="wl-title">{title}</strong>
        <span className="wl-meta muted small">{meta}</span>
      </div>
      <div className="wl-end">{end}</div>
      {children && <div className="wl-extra-row">{children}</div>}
    </li>
  )
}

function EntryRow({ e }: { e: StatementEntry }) {
  const { t } = useT()
  const out = e.amount.minor.startsWith('-')
  return (
    <Row
      icon={out ? ArrowUpRight : ArrowDownLeft}
      tone={out ? 'out' : 'in'}
      title={entryLabel(e, t)}
      meta={<DateText iso={e.at} style="smart" />}
      end={
        <>
          <strong className={'wl-amt ' + (out ? 'out' : 'in')}>
            <bdi dir="ltr">{out ? '−' : '+'}<MoneyText minor={e.amount.minor.replace(/^-/, '')} asset={e.amount.asset} /></bdi>
          </strong>
          <StatusChip tone={out ? 'neutral' : 'ok'}>{out ? t('Spent') : t('Received')}</StatusChip>
        </>
      }
    />
  )
}

function TopupRow({ x, address, hot, noteText, onAgain }: { x: Topup; address: string | null; hot: boolean; noteText: (s: string | undefined | null) => string; onAgain: () => void }) {
  const { t } = useT()
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLLIElement>(null)
  useEffect(() => {
    if (hot) ref.current?.scrollIntoView({ block: 'nearest' })
  }, [hot])
  const chip =
    x.state === 'approved' ? <StatusChip tone="ok">{t('Approved')}</StatusChip> : x.state === 'rejected' ? <StatusChip tone="danger">{t('Rejected')}</StatusChip> : x.state === 'crediting' ? <StatusChip tone="warn">{t('Crediting')}</StatusChip> : <StatusChip tone="warn">{t('Awaiting payment')}</StatusChip>
  const icon = x.state === 'approved' ? ArrowDownLeft : x.state === 'rejected' ? XCircle : Clock
  const tone = x.state === 'approved' ? 'in' : x.state === 'rejected' ? 'bad' : 'wait'
  return (
    <Row
      rowRef={ref}
      hot={hot}
      icon={icon}
      tone={tone}
      title={t('Wallet top-up')}
      meta={
        <>
          <DateText iso={x.created_at} style="smart" />
          <span className="mono">{x.memo}</span>
        </>
      }
      end={
        <>
          <strong className={'wl-amt' + (x.state === 'approved' ? ' in' : '')}>
            <bdi dir="ltr">{x.state === 'approved' ? '+' : ''}<MoneyText minor={x.amount.minor} asset={x.amount.asset} /></bdi>
          </strong>
          {chip}
        </>
      }
    >
      {x.state === 'rejected' && <p className="wl-reason">{t('Reason: {note}', { note: noteText(x.note) })}</p>}
      {x.state === 'rejected' && (
        <Button variant="secondary" size="sm" onClick={onAgain}>
          {t('Request again')}
        </Button>
      )}
      {x.state === 'pending' && address && (
        <>
          <Button variant="ghost" size="sm" aria-expanded={open} onClick={() => setOpen(!open)}>
            {open ? t('Hide payment details') : t('Show payment details')}
          </Button>
          {open && <PayInstructions address={address} topup={x} />}
        </>
      )}
    </Row>
  )
}

// ── top-up (amount, then address and memo) ─────────────────────────────────

const QUICK = [1, 5, 10]

function Steps({ at }: { at: 1 | 2 }) {
  const { t } = useT()
  return (
    <ol className="wl-steps" aria-label={t('Steps')}>
      {([1, 2] as const).map((i) => (
        <li key={i} aria-current={at === i ? 'step' : undefined} className={at > i ? 'done' : at === i ? 'on' : ''}>
          <span className="wl-step-n">{at > i ? <CheckCircle2 aria-hidden /> : n(i)}</span>
          {i === 1 ? t('Amount') : t('Pay')}
        </li>
      ))}
    </ol>
  )
}

function TopupForm({ address, prefill, onCreated }: { address: string | null; prefill: string; onCreated: (id: number) => void }) {
  const { t } = useT()
  const toast = useToast()
  const errText = useApiError()
  const [amountText, setAmountText] = useState(prefill)
  const [touched, setTouched] = useState(false)
  const [busy, setBusy] = useState(false)
  const [created, setCreated] = useState<Topup | null>(null)
  const [formError, setFormError] = useState('')
  useEffect(() => {
    if (prefill) {
      setAmountText(prefill)
      setCreated(null)
    }
  }, [prefill])
  const minor = toMinor(amountText)
  const err = touched && minor === null ? t('Enter a positive number with at most 9 decimal places.') : null

  async function submit() {
    setTouched(true)
    if (minor === null) return
    setBusy(true)
    setFormError('')
    try {
      const r = await api.topup('TON', minor, 'crypto', '')
      setCreated(r)
      toast('ok', t('Top-up request created'))
      onCreated(r.id)
    } catch (e) {
      setFormError(errText(e))
    } finally {
      setBusy(false)
    }
  }

  if (address === null) return <Skeleton.Form fields={3} />
  if (address === '')
    return (
      <section className="card">
        <h2 className="wl-h">{t('Add to your balance')}</h2>
        <Notice tone="warn">{t('Top-up from this page is not set up yet. Contact support to add to your balance.')}</Notice>
      </section>
    )
  if (created)
    return (
      <section className="card" aria-live="polite">
        <Steps at={2} />
        <h2 className="wl-h">{t('Request created — now send the payment')}</h2>
        <PayInstructions address={address} topup={created} />
        <Button variant="secondary" onClick={() => { setCreated(null); setAmountText(''); setTouched(false) }}>
          {t('Create another request')}
        </Button>
      </section>
    )
  return (
    <section className="card">
      <Steps at={1} />
      <h2 className="wl-h">{t('Add to your balance')}</h2>
      <p className="lead">{t('Choose an amount. Next you get an address and a code to pay with.')}</p>
      <form
        className="stack-sm"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        <div className="wl-quick" role="group" aria-label={t('Quick amounts')}>
          {QUICK.map((q) => (
            <button key={q} type="button" className="fchip" aria-pressed={amountText === String(q)} onClick={() => { setAmountText(String(q)); setTouched(true) }}>
              <bdi dir="ltr">{n(q)} TON</bdi>
            </button>
          ))}
        </div>
        <Field label={t('Amount (TON)')} error={err} hint={t('You pay in TON.')}>
          <TextInput ltr inputMode="decimal" autoComplete="off" value={amountText} onChange={(e) => setAmountText(e.target.value)} onBlur={() => amountText && setTouched(true)} placeholder="5" />
        </Field>
        {formError && <Notice tone="error">{formError}</Notice>}
        <Button type="submit" loading={busy} disabled={minor === null} disabledReason={minor === null ? t('Enter the amount first.') : undefined}>
          {t('Create top-up request')}
        </Button>
      </form>
    </section>
  )
}

function PayInstructions({ address, topup }: { address: string; topup: Topup }) {
  const { t } = useT()
  return (
    <div className="pay">
      <p className="pay-total">
        {t('Send exactly')} <strong><MoneyText minor={topup.amount.minor} asset={topup.amount.asset} /></strong>
      </p>
      <CopyField label={t('TON wallet address')} value={address} />
      <CopyField label={t('Amount')} value={plainAmount(topup.amount.minor)} />
      <CopyField label={t('Comment (memo) — required')} value={topup.memo} />
      <Notice tone="warn">{t('Write the code above in the transfer’s comment field. Without it we cannot tell the payment is yours.')}</Notice>
      <ol className="pay-steps">
        <li>{t('Open your TON wallet and send the amount to the address.')}</li>
        <li>{t('Put the code in the comment.')}</li>
        <li>{t('The payment is confirmed automatically about a minute after the transfer, and your balance updates. If the amount or the comment does not match, an operator will review it. The request here shows its status.')}</li>
      </ol>
    </div>
  )
}
