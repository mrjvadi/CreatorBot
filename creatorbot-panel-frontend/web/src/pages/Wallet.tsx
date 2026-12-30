import { useEffect, useRef, useState } from 'react'
import { CheckCircle2, ExternalLink, Plus, Wallet as WalletIcon } from 'lucide-react'
import { api, type Config, type StatementEntry, type Topup, type Wallet } from '../api'
import { useT } from '../i18n'
import { n, toMinor, useLoad } from '../lib'
import { Button, CopyField, DateText, EmptyState, ErrorState, Field, LinkButton, MoneyText, Notice, PageHeader, Skeleton, StatusChip, TextInput, useToast } from '../ui'
import { plainAmount, useApiError, useBotLinks, useLive, useNoteText } from './customer'

export function WalletPage() {
  const { t } = useT()
  const [w, reload] = useLive(() => api.wallet(), [])
  const [cfg] = useLoad<Config>(() => api.config(), [])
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
      <View w={w.data} address={cfg.state === 'ok' ? (cfg.data.ton_deposit_address ?? '') : null} reload={reload} />
      <Statement />
    </>
  )
}

const stateRank = (x: Topup) => (x.state === 'pending' || x.state === 'crediting' ? 0 : 1)

function View({ w, address, reload }: { w: Wallet; address: string | null; reload: () => void }) {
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
  const topups = [...w.topups].sort((a, b) => stateRank(a) - stateRank(b) || +new Date(b.created_at) - +new Date(a.created_at))
  const open = () => {
    setFormOpen(true)
    window.setTimeout(() => formRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' }), 50)
  }
  return (
    <div className="wal">
      <section className="card wal-bal wal-a-bal" aria-labelledby="bal-h">
        <h2 id="bal-h">{t('Spendable balance')}</h2>
        <div className="wal-big">
          <MoneyText minor={spend.minor || '0'} asset={asset} />
        </div>
        {credit && (
          <p className="wal-credit">
            <span className="muted">{t('Internal credit')}</span> <MoneyText minor={credit.minor} asset={credit.asset} />
          </p>
        )}
        {others.length > 0 && (
          <p className="wal-others muted small">
            {others.map((a) => (
              <span key={a.asset}>
                <MoneyText minor={a.minor} asset={a.asset} />
              </span>
            ))}
          </p>
        )}
        <Button icon={Plus} className="wal-open" onClick={open}>
          {t('Top up')}
        </Button>
        <div className="wal-bot">
          {links.wallet('topup') && (
            <LinkButton href={links.wallet('topup')} external variant="secondary" size="sm" icon={ExternalLink}>
              {t('Top up in the wallet bot')}
            </LinkButton>
          )}
          <p className="muted small">
            {links.wallet() ? (
              <a href={links.wallet()} target="_blank" rel="noreferrer noopener">{t('Transfers and withdrawals are in the wallet bot')}</a>
            ) : (
              t('Transfers and withdrawals are in the wallet bot')
            )}
          </p>
        </div>
      </section>

      <section className="card wal-a-hist" aria-labelledby="hist-h">
        <h2 id="hist-h">{t('Recent top-ups')}</h2>
        {topups.length === 0 ? (
          <EmptyState icon={WalletIcon} title={t('No top-up requests yet')} action={<Button variant="secondary" onClick={open}>{t('Top up')}</Button>}>
            {t('When you ask for a top-up it shows up here with its status.')}
          </EmptyState>
        ) : (
          <ul className="wal-list">
            {topups.map((x) => (
              <HistoryRow
                key={x.id}
                x={x}
                address={address}
                hot={highlight === x.id}
                onAgain={() => {
                  setPrefill(plainAmount(x.amount.minor))
                  open()
                }}
              />
            ))}
          </ul>
        )}
      </section>

      <div ref={formRef} className={'wal-a-form' + (formOpen ? ' open' : '')}>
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

const QUICK = [1, 5, 10]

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
        <h2>{t('Add to your balance')}</h2>
        <Notice tone="warn">{t('Top-up from this page is not set up yet. Contact support to add to your balance.')}</Notice>
      </section>
    )
  if (created)
    return (
      <section className="card" aria-live="polite">
        <div className="wal-done">
          <CheckCircle2 aria-hidden />
          <h2>{t('Request created — now send the payment')}</h2>
        </div>
        <PayInstructions address={address} topup={created} />
        <Button variant="secondary" onClick={() => { setCreated(null); setAmountText(''); setTouched(false) }}>
          {t('Create another request')}
        </Button>
      </section>
    )
  return (
    <section className="card">
      <h2>{t('Add to your balance')}</h2>
      <p className="lead">{t('Choose an amount. Next you get an address and a code to pay with.')}</p>
      <form
        className="stack-sm"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        <Field label={t('Amount (TON)')} error={err} hint={t('You pay in TON.')}>
          <TextInput ltr inputMode="decimal" autoComplete="off" value={amountText} onChange={(e) => setAmountText(e.target.value)} onBlur={() => amountText && setTouched(true)} placeholder="5" />
        </Field>
        <div className="wal-quick" role="group" aria-label={t('Quick amounts')}>
          {QUICK.map((q) => (
            <button key={q} type="button" className="fchip" onClick={() => { setAmountText(String(q)); setTouched(true) }}>
              <bdi dir="ltr">{n(q)} TON</bdi>
            </button>
          ))}
        </div>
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

function HistoryRow({ x, address, hot, onAgain }: { x: Topup; address: string | null; hot: boolean; onAgain: () => void }) {
  const { t } = useT()
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLLIElement>(null)
  useEffect(() => {
    if (hot) ref.current?.scrollIntoView({ block: 'nearest' })
  }, [hot])
  const noteText = useNoteText()
  const chip =
    x.state === 'approved' ? <StatusChip tone="ok">{t('Approved')}</StatusChip> : x.state === 'rejected' ? <StatusChip tone="danger">{t('Rejected')}</StatusChip> : x.state === 'crediting' ? <StatusChip tone="warn">{t('Crediting')}</StatusChip> : <StatusChip tone="warn">{t('Awaiting payment')}</StatusChip>
  return (
    <li ref={ref} className={'wal-row' + (hot ? ' hot' : '')}>
      <div className="wal-row-main">
        <strong className="wal-amt">
          <MoneyText minor={x.amount.minor} asset={x.amount.asset} />
        </strong>
        {chip}
      </div>
      <div className="wal-row-meta muted small">
        <DateText iso={x.created_at} style="smart" />
        <span className="mono">{x.memo}</span>
      </div>
      {x.state === 'rejected' && <p className="wal-reason">{t('Reason: {note}', { note: noteText(x.note) })}</p>}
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
    </li>
  )
}

// ── statement (read only) ──────────────────────────────────────────────────

// Every ledger reason the wallet can post, worded as the wallet bot words it.
// An unknown reason is a plain «تراکنش», never the internal string.
const REASON_LABEL: Record<string, string> = {
  topup: 'Wallet top-up',
  manual_credit: 'Manual balance credit',
  'hold.place': 'Bot purchase reserved',
  'hold.capture': 'Bot purchase',
  purchase: 'Bot purchase',
  'hold.release': 'Purchase refunded',
  'withdraw.hold': 'Withdrawal requested',
  'withdraw.release': 'Withdrawal returned',
  'withdraw.sent': 'Withdrawal sent',
  'credit.grant': 'Gift credit',
  payment: 'Payment',
  ads_budget: 'Campaign budget',
  ads_refund: 'Campaign budget refunded',
  ads_payout: 'Ads earnings',
}

function entryLabel(e: StatementEntry, t: (k: string) => string): string {
  const out = e.amount.minor.startsWith('-')
  if (e.reason === 'p2p') return t(out ? 'To another user' : 'From another user')
  return t(REASON_LABEL[e.reason] ?? 'Transaction')
}

function Statement() {
  const { t } = useT()
  const [s] = useLive(() => api.walletStatement(10), [])
  // The statement is an extra: if the wallet cannot answer, the page is the
  // same without it.
  if (s.state !== 'ok') return null
  const rows = s.data.entries ?? []
  return (
    <section className="card wal-stmt" aria-labelledby="stmt-h">
      <h2 id="stmt-h">{t('Statement')}</h2>
      {rows.length === 0 ? (
        <p className="muted">{t('No transactions yet. After your first top-up they show here.')}</p>
      ) : (
        <ul className="wal-list">
          {rows.map((e) => {
            const out = e.amount.minor.startsWith('-')
            return (
              <li key={e.seq} className="wal-row">
                <div className="wal-row-main">
                  <span>{entryLabel(e, t)}</span>
                  <strong className="wal-amt">
                    <StatusChip tone={out ? 'neutral' : 'ok'}>{out ? t('Spent') : t('Received')}</StatusChip>{' '}
                    <MoneyText minor={e.amount.minor.replace(/^-/, '')} asset={e.amount.asset} />
                  </strong>
                </div>
                <div className="wal-row-meta muted small">
                  <DateText iso={e.at} style="smart" />
                </div>
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}
