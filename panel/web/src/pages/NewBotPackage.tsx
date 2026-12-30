import { useMemo, useState } from 'react'
import { Bot as BotIcon, Boxes, Check, ClipboardPaste, ExternalLink } from 'lucide-react'
import { ApiError, formKey, packages, type PackageCatalog, type PackageList } from '../api'
import { useT } from '../i18n'
import { n } from '../lib'
import { Button, Field, LinkButton, Notice, Select, TextInput } from '../ui'
import { limitText, PackageBars, PKG_CHOICE, ramText, usePackageError } from './packages'
import '../styles/pages/packages.css'

// Creating a bot INSIDE a package: free, same token rules as a purchase. The
// token is a secret: it goes to the hub in the POST and is never stored here.

const TOKEN_RE = /^\d+:[\w-]{30,}$/

function pickedPackage(): string {
  try {
    return sessionStorage.getItem(PKG_CHOICE) ?? ''
  } catch {
    return ''
  }
}

export function NewBotInPackage({ mine, cat, other }: { mine: PackageList; cat: PackageCatalog; other?: () => void }) {
  const { t, tn } = useT()
  const err = usePackageError()
  const active = mine.items.filter((p) => p.state === 'active')
  const room = active.filter((p) => !p.full)
  const [id, setId] = useState(() => {
    const want = pickedPackage()
    return room.find((p) => p.id === want)?.id ?? room[0]?.id ?? ''
  })
  const pkg = room.find((p) => p.id === id)
  const products = useMemo(() => {
    if (!pkg) return []
    const quotas = cat.product_quotas ?? []
    const all = quotas.map((q) => ({ slug: q.product, title: q.title }))
    return pkg.plan.all_products ? all : pkg.plan.products.map((x) => ({ slug: x.slug, title: x.title }))
  }, [pkg, cat])
  const [product, setProduct] = useState('')
  const chosen = products.find((x) => x.slug === product)?.slug ?? products[0]?.slug ?? ''
  const [token, setToken] = useState('')
  const [title, setTitle] = useState('')
  const [touched, setTouched] = useState(false)
  const [tokenErr, setTokenErr] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [done, setDone] = useState<string | null>(null)
  const [key] = useState(formKey)
  const ok = TOKEN_RE.test(token.trim())

  if (done)
    return (
      <div className="pk-in pk-done">
        <span className="empty-icon ok"><Check aria-hidden /></span>
        <h2>{t('Your bot is being set up')}</h2>
        <p className="mono">@{done}</p>
        <p className="muted">{t('This usually takes under a minute.')}</p>
        <div className="pk-actions">
          <LinkButton to="/bots">{t('Go to my bots')}</LinkButton>
          <LinkButton to="/packages" variant="secondary">{t('My packages')}</LinkButton>
        </div>
      </div>
    )

  if (room.length === 0) {
    const full = active[0]
    return (
      <div className="pk-in pk-done">
        {!full && mine.items.length === 0 && <span className="empty-icon"><Boxes aria-hidden /></span>}
        {full ? (
          <Notice tone="warn" title={t('Your package is full')}>
            {t('{plan} is full: {limit}. Buy another package to add more bots.', { plan: full.plan.title, limit: limitText(t, full.full) })}
          </Notice>
        ) : mine.items.length > 0 ? (
          <Notice tone="warn" title={t('You have no active package')}>{t('Your packages have ended. Renew one or buy a new package to create bots.')}</Notice>
        ) : (
          <Notice tone="info" title={t('Create bots with a package')}>{t('Buy a package once, then create several bots inside it.')}</Notice>
        )}
        {full && <div className="pk-capacity card"><PackageBars p={full} /></div>}
        <div className="pk-actions">
          <LinkButton to="/packages">{full ? t('Buy the next package') : t('See packages')}</LinkButton>
          {other && <Button variant="secondary" onClick={other}>{t('Buy a single bot instead')}</Button>}
        </div>
      </div>
    )
  }

  async function create() {
    setTouched(true)
    if (!ok || !pkg || !chosen) return
    setBusy(true)
    setError('')
    setTokenErr('')
    try {
      const p = await packages.createBot(pkg.id, { product: chosen, title: title.trim(), bot_token: token.trim(), key })
      setDone(p.username)
    } catch (e) {
      if (e instanceof ApiError && e.reason === 'bad_token') setTokenErr(err(e))
      else setError(err(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="pk-new-grid" noValidate onSubmit={(e) => { e.preventDefault(); void create() }}>
      <div className="pk-new-main">
        {pkg && (
          <p className="pk-mini muted small">
            {t('Inside {plan}', { plan: pkg.plan.title })} · {tn('{n} bot place left', '{n} bot places left', pkg.plan.max_bots - pkg.used.bots, { n: n(pkg.plan.max_bots - pkg.used.bots) })}
          </p>
        )}
        {room.length > 1 && (
          <div className="pk-pick" role="radiogroup" aria-label={t('Package')}>
            {room.map((p) => (
              <button key={p.id} type="button" role="radio" aria-checked={p.id === id} className="pk-opt" onClick={() => setId(p.id)}>
                <strong>{p.plan.title}</strong>
                <span className="muted small">{t('{a} of {b} bots used', { a: n(p.used.bots), b: n(p.plan.max_bots) })} · {ramText(t, p.used.ram_mb)} / {ramText(t, p.plan.ram_mb)}</span>
              </button>
            ))}
          </div>
        )}
        <section className="card nb-guide" aria-labelledby="pk-guide-h">
          <div className="nb-guide-h">
            <h2 id="pk-guide-h">{t('How do I get a bot token?')}</h2>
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
          {products.length > 1 && (
            <Field label={t('Kind of bot')}>
              <Select value={chosen} onChange={(e) => setProduct(e.target.value)}>
                {products.map((x) => <option key={x.slug} value={x.slug}>{x.title}</option>)}
              </Select>
            </Field>
          )}
          <Field
            label={t('Bot token')}
            hint={t('It is checked with Telegram and stored encrypted. It is never shown again.')}
            error={tokenErr || (touched && token && !ok ? t('This does not look like a bot token.') : touched && !token ? t('Paste the bot token first.') : null)}
          >
            <div className="nb-token">
              <TextInput ltr value={token} onChange={(e) => { setToken(e.target.value); setTokenErr('') }} autoComplete="off" spellCheck={false} placeholder="123456789:ABC…" />
              {'readText' in (navigator.clipboard ?? {}) && (
                <Button variant="secondary" icon={ClipboardPaste} onClick={() => void navigator.clipboard.readText().then((v) => { setToken(v.trim()); setTouched(true) }, () => undefined)}>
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
      <aside className="card pk-capacity nb-sum" aria-label={t('Inside {plan}', { plan: pkg?.plan.title ?? '' })}>
        {pkg && (
          <>
            <h2>{t('Inside {plan}', { plan: pkg.plan.title })}</h2>
            <p className="muted small">{tn('{n} bot place left', '{n} bot places left', pkg.plan.max_bots - pkg.used.bots, { n: n(pkg.plan.max_bots - pkg.used.bots) })}</p>
            <PackageBars p={pkg} />
          </>
        )}
        {error && <Notice tone="error">{error}</Notice>}
        <Button type="submit" block loading={busy} icon={BotIcon}>{busy ? t('Building…') : t('Create the bot for free')}</Button>
        {other && <Button variant="ghost" block onClick={other} disabled={busy}>{t('Buy a single bot instead')}</Button>}
      </aside>
    </form>
  )
}
