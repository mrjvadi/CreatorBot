import { useEffect, useMemo, useState } from 'react'
import { ArrowLeft, Bot as BotIcon, Check, ClipboardPaste, ExternalLink, FolderUp, KeyRound, Minus, Package, Plus, ShieldCheck, type LucideIcon } from 'lucide-react'
import { api, ApiError, formKey, type Catalog, type Plan, type Product, type Purchase, type Wallet } from '../api'
import { useT } from '../i18n'
import { money, n, NEWBOT_DRAFT, useLoad } from '../lib'
import { planSeats } from './botSeats'
import { Badge, Button, EmptyState, ErrorState, Field, LinkButton, MoneyText, Notice, PageHeader, Skeleton, TextInput } from '../ui'
import { HealthChip, useApiError, useLive } from './customer'
import { NewBotInPackage } from './NewBotPackage'

// Three steps and a result. One form key for the whole visit: a "create" that
// timed out and is pressed again finds the purchase it already made.
// The draft (product, plan, name) lives in sessionStorage so a trip to the
// wallet does not lose it. The bot TOKEN is a secret and is never stored: on
// the way back the customer pastes it again. The draft is removed once the
// bot is created, when the wizard is left for anywhere but the wallet, and on
// logout.

const DRAFT = NEWBOT_DRAFT
type Draft = { product: string; plan: string; title: string }
function readDraft(): Draft {
  try {
    const d = JSON.parse(sessionStorage.getItem(DRAFT) ?? '{}') as Partial<Draft>
    return { product: d.product ?? '', plan: d.plan ?? '', title: d.title ?? '' }
  } catch {
    return { product: '', plan: '', title: '' }
  }
}
const TOKEN_RE = /^\d+:[\w-]{30,}$/

const PRODUCT_ICON: Record<string, LucideIcon> = { uploader: FolderUp, guardian: ShieldCheck, vpn: KeyRound }
const iconOf = (slug: string): LucideIcon => PRODUCT_ICON[slug] ?? Package

function LegacyNewBot() {
  const { t } = useT()
  const [cat, reload] = useLoad(() => api.catalog(), [])
  const head = <PageHeader title={t('Create a new bot')} back={{ to: '/bots', label: t('My bots') }} />
  if (cat.state === 'loading')
    return (
      <>
        {head}
        <Skeleton.List rows={3} />
      </>
    )
  if (cat.state === 'error')
    return (
      <>
        {head}
        <ErrorState title={t('The catalogue could not be loaded')} error={cat.error} onRetry={reload} />
      </>
    )
  if (cat.data.products.length === 0)
    return (
      <>
        {head}
        <EmptyState icon={Package} title={t('Nothing is for sale right now')} />
      </>
    )
  return (
    <>
      {head}
      <Wizard cat={cat.data} />
    </>
  )
}

// With package plans on sale the page opens on «inside a package» (free for a
// customer who has room) and keeps the single-bot purchase one tap away. With
// no package plan the page is exactly the single-bot wizard.
export function NewBotPage() {
  const { t } = useT()
  const [info] = useLoad(async () => {
    const cat = await api.packages.catalog().catch(() => ({ plans: [] }))
    if (cat.plans.length === 0) return null
    return { cat, mine: await api.packages.list() }
  }, [])
  const [single, setSingle] = useState(false)
  if (info.state === 'loading')
    return (
      <>
        <PageHeader title={t('Create a new bot')} back={{ to: '/bots', label: t('My bots') }} />
        <Skeleton.List rows={3} />
      </>
    )
  if (info.state === 'error' || info.data === null || single) return <LegacyNewBot />
  return (
    <>
      <PageHeader title={t('Create a new bot')} back={{ to: '/bots', label: t('My bots') }} />
      <NewBotInPackage mine={info.data.mine} cat={info.data.cat} other={() => setSingle(true)} />
    </>
  )
}

type Step = 1 | 2 | 3

function Wizard({ cat }: { cat: Catalog }) {
  const { t, tn } = useT()
  const errText = useApiError()
  const [key] = useState(formKey)
  const draft0 = useMemo(readDraft, [])
  const single = cat.products.length === 1
  const [productId, setProductId] = useState(single ? (cat.products[0]?.id ?? '') : draft0.product)
  const product: Product | undefined = cat.products.find((p) => p.id === productId)
  const [planId, setPlanId] = useState(draft0.plan)
  const plan = product?.plans.find((p) => p.id === planId)
  const [pickId, setPickId] = useState(draft0.plan)
  const picked = product?.plans.find((p) => p.id === pickId)
  const [token, setToken] = useState('')
  const restored = !!(draft0.product || draft0.plan)
  const [title, setTitle] = useState(draft0.title)
  const [tokenTouched, setTokenTouched] = useState(false)
  const [tokenErr, setTokenErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<{ msg: string; reason: string } | null>(null)
  const [result, setResult] = useState<Purchase | null>(null)
  const [wallet, setWallet] = useState<Wallet | null>(null)
  const step: Step = !product ? 1 : !plan ? 2 : 3
  const [view, setView] = useState<Step>(step)
  useEffect(() => setView(step), [step])

  useEffect(() => {
    try {
      sessionStorage.setItem(DRAFT, JSON.stringify({ product: productId, plan: planId, title }))
    } catch {
      /* private mode */
    }
  }, [productId, planId, title])
  // leaving for anywhere but the wallet is a cancel: forget the draft
  useEffect(
    () => () => {
      if (!window.location.hash.startsWith('#/wallet')) {
        try {
          sessionStorage.removeItem(DRAFT)
        } catch {
          /* private mode */
        }
      }
    },
    [],
  )
  useEffect(() => {
    if (view === 3) api.wallet().then(setWallet, () => setWallet(null))
  }, [view])

  const cost = plan && !plan.free ? Number(plan.price.minor) : 0
  const spendable = wallet ? Number(wallet.balance.spendable.minor || 0) : null
  const missing = spendable !== null && cost > spendable ? cost - spendable : 0
  const tokenOk = TOKEN_RE.test(token.trim())

  async function create() {
    if (!plan) return
    setTokenTouched(true)
    if (!tokenOk) return
    setBusy(true)
    setError(null)
    setTokenErr('')
    try {
      const p = await api.create(plan.id, title.trim(), token.trim(), key)
      sessionStorage.removeItem(DRAFT)
      setResult(p)
    } catch (e) {
      const reason = e instanceof ApiError ? e.reason : ''
      if (reason === 'bad_token') setTokenErr(errText(e))
      else setError({ msg: errText(e), reason })
    } finally {
      setBusy(false)
    }
  }

  if (result) return <Result p={result} />

  const labels = [t('Choose a bot'), t('Choose a plan'), t('Connect token and pay')]
  const goto = (s: Step) => {
    if (s === 1 && !single) {
      setProductId('')
      setPlanId('')
      setPickId('')
    } else if (s <= 2) setPlanId('')
  }
  return (
    <div className="nb">
      <Stepper step={view} labels={labels} onGo={(s) => goto(s)} single={single} />

      {view === 1 && (
        <div className="nb-products" role="radiogroup" aria-label={labels[0]}>
          {cat.products.map((p) => {
            const paid = p.plans.filter((x) => !x.free).sort((a, b) => Number(a.price.minor) - Number(b.price.minor))
            const hasFree = p.plans.some((x) => x.free)
            const Icon = iconOf(p.slug)
            return (
              <button key={p.id} type="button" role="radio" aria-checked={p.id === productId} className="nb-card" onClick={() => { setProductId(p.id); setPlanId(''); setPickId('') }}>
                <span className="nb-card-top">
                  <span className="nb-ico"><Icon size={22} aria-hidden /></span>
                  {hasFree && <Badge tone="ok">{t('Free')}</Badge>}
                </span>
                <span className="nb-card-t">{p.title}</span>
                <span className="nb-card-d">{p.description}</span>
                <span className="nb-card-f">
                  <span className="nb-from">
                    {paid[0] ? (
                      <>
                        <small>{t('From')}</small> <MoneyText minor={paid[0].price.minor} asset={paid[0].price.asset} />
                      </>
                    ) : (
                      <small>{t('Free')}</small>
                    )}
                  </span>
                  <span className="nb-plans-n">{tn('{n} plan', '{n} plans', p.plans.length, { n: n(p.plans.length) })}</span>
                  <ArrowLeft size={16} className="nb-go flip-ltr" aria-hidden />
                </span>
              </button>
            )
          })}
        </div>
      )}

      {view === 2 && product && (
        <>
          <div className="nb-prod">
            <span className="nb-ico sm">{(() => { const I = iconOf(product.slug); return <I size={16} aria-hidden /> })()}</span>
            <strong>{product.title}</strong>
            {!single && (
              <Button variant="ghost" size="sm" onClick={() => goto(1)}>
                {t('Back')}
              </Button>
            )}
          </div>
          <div className="nb-plans" role="radiogroup" aria-label={labels[1]}>
            {product.plans.map((p) => (
              <PlanCard key={p.id} p={p} selected={p.id === pickId} onPick={() => setPickId(p.id)} />
            ))}
          </div>
        </>
      )}

      {view === 3 && product && plan && (
        <form
          className="nb-pay"
          noValidate
          onSubmit={(e) => {
            e.preventDefault()
            void create()
          }}
        >
          <div className="nb-form">
            <section className="card nb-guide" aria-labelledby="nb-guide-h">
              <div className="nb-guide-h">
                <h2 id="nb-guide-h">{t('How do I get a bot token?')}</h2>
                <LinkButton href="https://t.me/BotFather" external variant="secondary" size="sm" icon={ExternalLink}>
                  {t('Open @BotFather')}
                </LinkButton>
              </div>
              <ol>
                <li><span className="nb-num">{n(1)}</span>{t('Message @BotFather in Telegram.')}</li>
                <li><span className="nb-num">{n(2)}</span>{t('Send /newbot and answer its questions.')}</li>
                <li><span className="nb-num">{n(3)}</span>{t('Copy the token it gives you and paste it below.')}</li>
              </ol>
            </section>
            <section className="card nb-fields">
              <Field
                label={t('Bot token')}
                hint={restored && !token ? t('For your security, enter the token again.') : t('It is checked with Telegram and stored encrypted. It is never shown again.')}
                error={tokenErr || (tokenTouched && token && !tokenOk ? t('This does not look like a bot token.') : tokenTouched && !token ? t('Paste the bot token first.') : null)}
              >
                <div className="nb-token">
                  <TextInput ltr value={token} onChange={(e) => { setToken(e.target.value); setTokenErr('') }} onBlur={() => token && setTokenTouched(true)} autoComplete="off" spellCheck={false} placeholder="123456789:ABC…" />
                  {'readText' in (navigator.clipboard ?? {}) && (
                    <Button
                      variant="secondary"
                      icon={ClipboardPaste}
                      onClick={() => void navigator.clipboard.readText().then((v) => { setToken(v.trim()); setTokenTouched(true) }, () => undefined)}
                    >
                      {t('Paste')}
                    </Button>
                  )}
                </div>
              </Field>
              <Field label={t('Bot name')} optional hint={t('Defaults to its Telegram name.')}>
                <TextInput value={title} onChange={(e) => setTitle(e.target.value)} maxLength={80} />
              </Field>
            </section>
          </div>

          <aside className="nb-sum card" aria-label={t('Order summary')}>
            <h2>{t('Order summary')}</h2>
            <p className="nb-sum-what">
              <span className="nb-ico sm">{(() => { const I = iconOf(product.slug); return <I size={16} aria-hidden /> })()}</span>
              <span><strong>{product.title}</strong><br />{plan.title} · {tn('{days} day', '{days} days', plan.term_days, { days: n(plan.term_days) })}</span>
            </p>
            <div className="nb-total">{plan.free ? t('Free') : <MoneyText minor={plan.price.minor} asset={plan.price.asset} />}</div>
            {!plan.free && wallet && (
              <dl className="nb-bal">
                <div>
                  <dt>{t('Your balance')}</dt>
                  <dd><MoneyText minor={wallet.balance.spendable.minor || '0'} asset={wallet.balance.spendable.asset || plan.price.asset} /></dd>
                </div>
                {!missing && (
                  <div>
                    <dt>{t('After purchase')}</dt>
                    <dd><MoneyText minor={Math.max(0, (spendable ?? 0) - cost)} asset={plan.price.asset} /></dd>
                  </div>
                )}
              </dl>
            )}
            {missing > 0 && (
              <Notice tone="error" action={<LinkButton to="/wallet?return=/new" variant="secondary" size="sm">{t('Top up your wallet')}</LinkButton>}>
                {t('You are short by {amount}.', { amount: money(missing, plan.price.asset) })}
              </Notice>
            )}
            {error && (
              <Notice tone="error" action={error.reason === 'insufficient_funds' ? <LinkButton to="/wallet?return=/new" variant="secondary" size="sm">{t('Top up your wallet')}</LinkButton> : undefined}>
                {error.msg}
              </Notice>
            )}
            <Button type="submit" block loading={busy} icon={BotIcon} disabled={missing > 0} disabledReason={missing > 0 ? t('Your balance is not enough.') : undefined}>
              {busy ? t('Building…') : plan.free ? t('Create for free') : t('Pay and create the bot')}
            </Button>
            <Button variant="ghost" block onClick={() => goto(2)} disabled={busy}>
              {t('Back')}
            </Button>
          </aside>
        </form>
      )}

      {view === 2 && picked && (
        <div className="nb-bar">
          <div>
            <div className="small muted">{picked.title}</div>
            <strong>{picked.free ? t('Free') : <MoneyText minor={picked.price.minor} asset={picked.price.asset} />}</strong>
          </div>
          <Button onClick={() => setPlanId(pickId)}>{t('Continue')}</Button>
        </div>
      )}
    </div>
  )
}

function Stepper({ step, labels, onGo, single }: { step: Step; labels: string[]; onGo: (s: Step) => void; single: boolean }) {
  const { t } = useT()
  const steps: Step[] = single ? [2, 3] : [1, 2, 3]
  const current = steps.indexOf(step) + 1
  const progress = t('Step {a} of {b}', { a: n(current), b: n(steps.length) })
  return (
    <div className="nb-stepper">
      <div className="nb-compact" role="group" aria-label={progress}>
        <span>{progress} · {labels[step - 1]}</span>
        <div className="nb-segs" aria-hidden>
          {steps.map((s) => <i key={s} className={s <= step ? 'on' : ''} />)}
        </div>
      </div>
      <ol className="nb-steps" aria-label={t('Steps')}>
        {steps.map((s, i) => {
          const label = labels[s - 1]
          const done = s < step
          return (
            <li key={s} className={s === step ? 'now' : done ? 'done' : ''} aria-current={s === step ? 'step' : undefined}>
              {done ? (
                <button type="button" className="nb-step-b" onClick={() => onGo(s)}>
                  <span className="dot"><Check size={14} aria-hidden /></span> {label}
                </button>
              ) : (
                <span className="nb-step-b">
                  <span className="dot">{n(i + 1)}</span> {label}
                </span>
              )}
            </li>
          )
        })}
      </ol>
    </div>
  )
}

function PlanCard({ p, selected, onPick }: { p: Plan; selected: boolean; onPick: () => void }) {
  const [mode] = useLoad(() => api.ads.platformMode().then((r) => r.mode), [])
  const seats = planSeats(p.free, p.platform_slots, mode.state === 'ok' ? mode.data : undefined)
  const { t, tn } = useT()
  const line = (ok: boolean, text: string) => (
    <li className={ok ? 'yes' : 'no'}>
      {ok ? <Check size={16} aria-hidden /> : <Minus size={16} aria-hidden />}
      <span>{text}</span>
    </li>
  )
  return (
    <button type="button" role="radio" aria-checked={selected} className="nb-plan" onClick={onPick}>
      <span className="nb-plan-head">
        <span className="nb-plan-t">{p.title}</span>
        {p.free ? <Badge tone="ok">{t('Free')}</Badge> : null}
        <span className="nb-radio" aria-hidden>{selected && <Check size={14} />}</span>
      </span>
      <span className="nb-plan-price">
        {p.free ? t('Free') : <MoneyText minor={p.price.minor} asset={p.price.asset} />}
        <span className="nb-plan-term">{tn('for {days} day', 'for {days} days', p.term_days, { days: n(p.term_days) })}</span>
      </span>
      <ul className="nb-plan-l">
        {line(p.renewable, p.renewable ? t('Can be renewed') : t('One term only'))}
        {line(p.grace_days > 0, p.grace_days > 0 ? tn('{n} day grace after it ends', '{n} days grace after it ends', p.grace_days, { n: n(p.grace_days) }) : t('No grace after it ends'))}
        {p.max_domains !== undefined && line(p.max_domains > 0, p.max_domains > 0 ? tn('Up to {n} custom domain', 'Up to {n} custom domains', p.max_domains, { n: n(p.max_domains) }) : t('No custom domain'))}
        {seats === null
          ? line(false, t('Platform ad buttons follow the platform’s current setting'))
          : line(seats === 0, seats === 0 ? t('No ad buttons') : p.free ? t('Includes the main sponsor button') : tn('With {n} ad button', 'With {n} ad buttons', seats, { n: n(seats) }))}
      </ul>
    </button>
  )
}

function Result({ p }: { p: Purchase }) {
  const { t } = useT()
  const [cur] = useLive(
    async () => {
      const list = await api.purchases()
      const mine = list.items.find((x) => x.id === p.id) ?? p
      const inst = mine.instance ? await api.instance(mine.instance).catch(() => null) : null
      return { mine, inst }
    },
    [p.id],
    (d) => d.mine.state !== 'refused' && d.mine.state !== 'failed' && d.inst?.health !== 'healthy',
    3000,
  )
  const now = cur.state === 'ok' ? cur.data : { mine: p, inst: null }
  const refused = now.mine.state === 'refused' || now.mine.state === 'failed'
  if (refused)
    return (
      <div className="nb-result">
        <Notice tone="error" title={t('The purchase did not go through')}>
          {/fund|balance|cover|insufficient/i.test(now.mine.failure ?? '') ? t('Your balance is not enough.') : t('Anything reserved is returned to your wallet. Try again in a moment.')}
        </Notice>
        <div className="nb-result-a">
          <LinkButton to="/wallet?return=/new">{t('Top up your wallet')}</LinkButton>
          <Button variant="secondary" onClick={() => window.location.reload()}>{t('Try again')}</Button>
        </div>
      </div>
    )
  return (
    <div className="nb-result">
      <span className="empty-icon ok"><Check aria-hidden /></span>
      <h2>{t('Your bot is being set up')}</h2>
      <p className="mono">@{p.username}</p>
      <div role="status" aria-live="polite">
        <HealthChip health={now.inst?.health ?? 'starting'} />
      </div>
      <p className="muted">{t('This usually takes under a minute.')}</p>
      <div className="nb-result-a">
        {now.inst ? <LinkButton to={`/bots/${encodeURIComponent(now.inst.id)}`}>{t('View the bot')}</LinkButton> : <LinkButton to="/bots">{t('Go to my bots')}</LinkButton>}
        <Button variant="secondary" icon={Plus} onClick={() => window.location.reload()}>
          {t('Create another bot')}
        </Button>
      </div>
    </div>
  )
}
