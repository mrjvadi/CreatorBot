import { useEffect, useMemo, useRef, useState, type InputHTMLAttributes, type Ref } from 'react'
import { Check, ExternalLink, Eye, EyeOff, QrCode as QrIcon, RefreshCw, Smartphone } from 'lucide-react'
import { ApiError, tgAccounts, type TgLogin, type TgStep, type TgStepError } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { qrMatrix, qrSvgPath } from '../../qr'
import { Button, Dialog, Field, Notice, TextInput } from '../../ui'
import { useFail } from './shared'
import '../../styles/pages/tg-accounts.css'

// The add-account dialog (design-system/.../pages/operator-tg-accounts.md §2.3).
// One thing per step. Everything typed here lives in this component's state
// and nowhere else: not storage, not the URL, not a draft. Closing the
// dialog (or the page) cancels the login on the daemon.

type Phase = 'form' | 'qr' | 'phone' | 'code' | 'password' | 'done' | 'failed'
const NAME_RE = /^[a-z0-9_-]{1,32}$/
const PROXY_RE = /^socks5h?:\/\/\S+$/i

// SecretInput: a password-type input with a show/hide button. Field wires
// id and aria-* onto this component; they are forwarded to the input.
function SecretInput({ ref, ...rest }: { ref?: Ref<HTMLInputElement> } & InputHTMLAttributes<HTMLInputElement>) {
  const { t } = useT()
  const [shown, setShown] = useState(false)
  return (
    <div className="tg-secret">
      <TextInput ltr {...rest} ref={ref} type={shown ? 'text' : 'password'} autoComplete="off" autoCapitalize="off" autoCorrect="off" spellCheck={false} />
      <button type="button" data-ui="btn" className="btn btn-ghost btn-icon" aria-label={shown ? t('Hide') : t('Show')} aria-pressed={shown} onClick={() => setShown((s) => !s)}>
        {shown ? <EyeOff aria-hidden /> : <Eye aria-hidden />}
      </button>
    </div>
  )
}

// useCountdown: whole seconds left until `until` (ms epoch), ticking each
// second; 0 when over or unset.
function useCountdown(until: number | null): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (until === null || until <= Date.now()) return
    setNow(Date.now())
    const id = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(id)
  }, [until])
  return until === null ? 0 : Math.max(0, Math.ceil((until - now) / 1000))
}

export function QrCode({ value }: { value: string }) {
  const { t } = useT()
  const art = useMemo(() => {
    try {
      return qrSvgPath(qrMatrix(value))
    } catch {
      return null
    }
  }, [value])
  if (!art) return <p className="field-error">{t('The code could not be drawn.')}</p>
  return (
    <div className="tg-qr">
      <svg viewBox={`0 0 ${art.size} ${art.size}`} role="img" aria-label={t('Login QR code. Scan it with Telegram on your phone.')} shapeRendering="crispEdges">
        <rect width={art.size} height={art.size} fill="#ffffff" />
        <path d={art.d} fill="#000000" />
      </svg>
    </div>
  )
}

export function AddAccountDialog({ onClose, onDone }: { onClose: () => void; onDone: (name: string, open: boolean) => void }) {
  const { t } = useT()
  const fail = useFail()

  const [phase, setPhase] = useState<Phase>('form')
  // step 1
  const [name, setName] = useState('')
  const [apiId, setApiId] = useState('')
  const [apiHash, setApiHash] = useState('')
  const [proxy, setProxy] = useState('')
  const [showProxy, setShowProxy] = useState(false)
  const [method, setMethod] = useState<'qr' | 'phone'>('qr')
  const [touched, setTouched] = useState<Record<string, boolean>>({})
  const [serverErr, setServerErr] = useState<Record<string, string>>({})
  // later steps
  const [flowId, setFlowId] = useState<string | null>(null)
  const [qrUrl, setQrUrl] = useState('')
  const [phone, setPhone] = useState('')
  const [code, setCode] = useState('')
  const [password, setPassword] = useState('')
  const [stepErr, setStepErr] = useState<string | null>(null)
  const [retryUntil, setRetryUntil] = useState<number | null>(null)
  const [failMsg, setFailMsg] = useState('')
  const [display, setDisplay] = useState('')
  const [created, setCreated] = useState('')
  const [busy, setBusy] = useState(false)
  const [pollFail, setPollFail] = useState(0)

  const wait = useCountdown(retryUntil)
  const live = useRef<string | null>(null) // flow id that still needs a cancel
  const inputRef = useRef<HTMLInputElement>(null)

  // ── cancel on every way out ────────────────────────────────────────────
  useEffect(() => {
    const bye = () => {
      if (live.current) tgAccounts.cancelOnUnload(live.current)
    }
    window.addEventListener('pagehide', bye)
    window.addEventListener('beforeunload', bye)
    return () => {
      window.removeEventListener('pagehide', bye)
      window.removeEventListener('beforeunload', bye)
      if (live.current) void tgAccounts.cancel(live.current).catch(() => {})
      live.current = null
    }
  }, [])

  function close() {
    if (live.current) {
      const f = live.current
      live.current = null
      void tgAccounts.cancel(f).catch(() => {})
    }
    onClose()
  }

  // ── applying what the daemon says ──────────────────────────────────────
  function toPhase(step: TgStep): Phase | null {
    return step === 'qr' ? 'qr' : step === 'phone' ? 'phone' : step === 'code' ? 'code' : step === 'password' ? 'password' : step === 'done' ? 'done' : null
  }

  function apply(r: TgLogin) {
    setFlowId(r.flow_id)
    if (r.qr_url) setQrUrl(r.qr_url)
    if (r.display) setDisplay(r.display)
    const e: TgStepError | undefined = r.error
    if (e) {
      if (e.fatal) {
        live.current = null
        setFailMsg(e.message)
        setPhase('failed')
        return
      }
      setStepErr(e.message || t('That did not work. Try again.'))
      setRetryUntil(e.retry_after_seconds ? Date.now() + e.retry_after_seconds * 1000 : null)
      // an expired code starts over from the phone, whatever step is echoed
      setPhase(e.reason === 'code_expired' ? 'phone' : (toPhase(r.step) ?? 'phone'))
      if (e.reason === 'code_expired') setCode('')
      return
    }
    setStepErr(null)
    setRetryUntil(null)
    const p = toPhase(r.step)
    if (r.step === 'done') {
      live.current = null
      setCreated(r.name)
      setPhase('done')
    } else if (r.step === 'cancelled') {
      live.current = null
      onClose()
    } else if (p) {
      setPhase((cur) => (cur === p ? cur : p))
    }
  }

  // A transport or HTTP failure on a later step (not a StepError).
  function stepFailure(e: unknown) {
    if (e instanceof ApiError) {
      if (e.status === 429) {
        setRetryUntil(Date.now() + 60_000)
        setStepErr(t('Too many attempts. Wait a minute.'))
        return
      }
      if (e.reason === 'no_flow' || e.reason === 'wrong_step') {
        live.current = null
        setFailMsg(t('This login has expired. Start again.'))
        setPhase('failed')
        return
      }
    }
    fail(e)
  }

  // ── step 1 ─────────────────────────────────────────────────────────────
  const nameErr = !NAME_RE.test(name) ? (name ? t('Use lowercase letters, digits, - and _ only (up to 32 characters).') : t('Enter a name for this account.')) : null
  const idErr = !/^[1-9]\d{0,12}$/.test(apiId.trim()) ? t('api_id is a number, for example 1234567.') : null
  const hashErr = !apiHash.trim() ? t('Enter the api_hash from my.telegram.org.') : apiHash.trim().length > 128 ? t('That api_hash is too long.') : null
  const proxyErr = proxy.trim() && !PROXY_RE.test(proxy.trim()) ? t('Write it as socks5://host:port or socks5://user:pass@host:port.') : null
  const show = (k: string, local: string | null) => serverErr[k] ?? (touched[k] ? local : null)
  const touch = (k: string) => () => setTouched((x) => ({ ...x, [k]: true }))
  const clearSrv = (k: string) => setServerErr((x) => (x[k] ? { ...x, [k]: '' } : x))

  async function begin() {
    setTouched({ name: true, api_id: true, api_hash: true, proxy: true })
    if (nameErr || idErr || hashErr || proxyErr) return
    setBusy(true)
    try {
      const r = await tgAccounts.start({ name, api_id: Number(apiId.trim()), api_hash: apiHash.trim(), proxy: proxy.trim() || undefined, method })
      live.current = r.flow_id
      setApiHash('') // the daemon has it now; this page does not need it again
      apply(r)
    } catch (e) {
      if (e instanceof ApiError && (e.reason === 'exists' || e.reason === 'busy')) {
        setServerErr({ name: e.reason === 'exists' ? t('This name is already taken.') : t('A login for this name is already running.') })
      } else if (e instanceof ApiError && e.reason === 'bad_name') {
        setServerErr({ name: t('Use lowercase letters, digits, - and _ only (up to 32 characters).') })
      } else if (e instanceof ApiError && (e.reason === 'bad_api' || e.reason === 'invalid_input')) {
        setServerErr({ api_hash: t('Telegram did not accept this api_id and api_hash. Check both.') })
      } else if (e instanceof ApiError && e.status === 429) {
        setServerErr({ name: t('Too many attempts. Wait a minute.') })
      } else fail(e)
    } finally {
      setBusy(false)
    }
  }

  // ── QR polling ─────────────────────────────────────────────────────────
  useEffect(() => {
    if (phase !== 'qr' || !flowId) return
    let stop = false
    let timer = 0
    let fails = 0
    const tick = async () => {
      if (stop) return
      if (!document.hidden) {
        try {
          const r = await tgAccounts.qr(flowId)
          if (stop) return
          fails = 0
          setPollFail(0)
          apply(r)
        } catch (e) {
          if (stop) return
          if (e instanceof ApiError && (e.reason === 'no_flow' || e.reason === 'wrong_step')) return stepFailure(e)
          fails++
          setPollFail(fails)
        }
      }
      if (!stop) timer = window.setTimeout(tick, 2000)
    }
    timer = window.setTimeout(tick, 1500)
    return () => {
      stop = true
      window.clearTimeout(timer)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [phase, flowId])

  // focus the field again when the step shows an error
  useEffect(() => {
    if (stepErr) inputRef.current?.focus()
  }, [stepErr, phase])

  async function step(run: (id: string) => Promise<TgLogin>, clear?: () => void) {
    if (!flowId) return
    setBusy(true)
    try {
      const r = await run(flowId)
      clear?.()
      apply(r)
    } catch (e) {
      stepFailure(e)
    } finally {
      setBusy(false)
    }
  }

  const stepNo = phase === 'form' ? 1 : phase === 'done' || phase === 'failed' ? 3 : 2
  const steps = [t('App details'), t('Sign in'), t('Finished')]
  const waitText = wait > 0 ? t('Try again in {n} seconds', { n: n(wait) }) : null
  // a screen reader hears the countdown at the start and every 10 s, not every tick
  const [said, setSaid] = useState('')
  useEffect(() => {
    if (wait === 0) setSaid('')
    else if (wait % 10 === 0 || said === '') setSaid(t('Try again in {n} seconds', { n: n(wait) }))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [wait])

  function retryButton(label: string, onClick: () => void, disabled?: boolean) {
    return (
      <Button variant="primary" loading={busy} disabled={disabled || wait > 0} onClick={onClick}>
        {waitText ?? label}
      </Button>
    )
  }

  return (
    <Dialog
      open
      onClose={close}
      title={t('Add a Telegram account')}
      icon={Smartphone}
      actions={
        phase === 'done' ? (
          <>
            <Button variant="secondary" onClick={() => onDone(created, false)}>{t('Close')}</Button>
            <Button variant="primary" data-initial="" onClick={() => onDone(created, true)}>{t('Open the account')}</Button>
          </>
        ) : phase === 'failed' ? (
          <>
            <Button variant="secondary" onClick={close}>{t('Close')}</Button>
            <Button variant="primary" data-initial="" onClick={() => { setPhase('form'); setFlowId(null); setStepErr(null); setRetryUntil(null); setApiHash('') }}>{t('Start again')}</Button>
          </>
        ) : (
          <>
            <button type="button" data-ui="btn" className="btn btn-secondary" onClick={close}>{t('Cancel')}</button>
            {phase === 'form' && <Button variant="primary" loading={busy} onClick={() => void begin()}>{t('Continue')}</Button>}
            {phase === 'phone' && retryButton(t('Send the code'), () => void step((id) => tgAccounts.phone(id, phone.trim()), () => setPhone('')), !phone.trim())}
            {phase === 'code' && retryButton(t('Confirm the code'), () => void step((id) => tgAccounts.code(id, code.trim()), () => setCode('')), !code.trim())}
            {phase === 'password' && retryButton(t('Sign in'), () => void step((id) => tgAccounts.password(id, password), () => setPassword('')), !password)}
          </>
        )
      }
    >
      <div className="tg-add stack-sm">
        <ol className="tg-steps" aria-label={t('Steps')}>
          {steps.map((s, i) => (
            <li key={s} aria-current={stepNo === i + 1 ? 'step' : undefined} className={stepNo > i + 1 ? 'is-done' : stepNo === i + 1 ? 'is-now' : undefined}>
              <span className="tg-step-n" aria-hidden>{stepNo > i + 1 ? <Check /> : n(i + 1)}</span>
              <span>{s}</span>
              {stepNo === i + 1 && <span className="sr">{t('Step {a} of {b}', { a: n(i + 1), b: n(3) })}</span>}
            </li>
          ))}
        </ol>

        <span className="sr" role="status" aria-live="polite">{said}</span>

        {phase === 'form' && (
          <form className="stack-sm" autoComplete="off" onSubmit={(e) => { e.preventDefault(); void begin() }}>
            <Field label={t('Account name')} required error={show('name', nameErr)} hint={t('Lowercase English letters, digits, - and _. You pick it; it never changes.')}>
              <TextInput ltr data-initial="" value={name} maxLength={32} autoComplete="off" autoCapitalize="off" spellCheck={false} onChange={(e) => { setName(e.target.value.trim()); clearSrv('name') }} onBlur={touch('name')} />
            </Field>
            <p className="muted small tg-howto">
              {t('Get api_id and api_hash from my.telegram.org -> API development tools. Make the app only for yourself.')}{' '}
              <a href="https://my.telegram.org" target="_blank" rel="noopener noreferrer" className="tg-ext">
                {t('Open my.telegram.org')}
                <ExternalLink aria-hidden />
              </a>
            </p>
            <Field label="api_id" required error={show('api_id', idErr)}>
              <TextInput ltr inputMode="numeric" value={apiId} autoComplete="off" onChange={(e) => setApiId(e.target.value)} onBlur={touch('api_id')} />
            </Field>
            <Field label="api_hash" required error={show('api_hash', hashErr)}>
              <SecretInput value={apiHash} onChange={(e) => { setApiHash(e.target.value); clearSrv('api_hash') }} onBlur={touch('api_hash')} />
            </Field>
            {!showProxy ? (
              <button type="button" className="tg-link" onClick={() => setShowProxy(true)}>{t('Add a proxy (optional)')}</button>
            ) : (
              <Field label={t('Proxy')} optional error={show('proxy', proxyErr)} hint={t('socks5://[user:pass@]host:port. Its password is stored encrypted and shown masked.')}>
                <TextInput ltr value={proxy} autoComplete="off" autoCapitalize="off" spellCheck={false} placeholder="socks5://host:port" onChange={(e) => setProxy(e.target.value)} onBlur={touch('proxy')} />
              </Field>
            )}
            <fieldset className="tg-methods">
              <legend className="field-label">{t('How do you want to sign in?')}</legend>
              <label className={'tg-method' + (method === 'qr' ? ' is-on' : '')}>
                <input type="radio" name="tg-method" value="qr" checked={method === 'qr'} onChange={() => setMethod('qr')} />
                <span className="tg-method-body">
                  <span className="tg-method-t"><QrIcon aria-hidden />{t('Scan a QR code')}<span className="badge badge-ok">{t('Recommended')}</span></span>
                  <span className="muted small">{t('You scan it with your phone. No code and no password are typed here, so nothing can leak on the way.')}</span>
                </span>
              </label>
              <label className={'tg-method' + (method === 'phone' ? ' is-on' : '')}>
                <input type="radio" name="tg-method" value="phone" checked={method === 'phone'} onChange={() => setMethod('phone')} />
                <span className="tg-method-body">
                  <span className="tg-method-t"><Smartphone aria-hidden />{t('Phone number and code')}</span>
                  <span className="muted small">{t('You type the phone number, the code Telegram sends, and the two-step password if the account has one.')}</span>
                </span>
              </label>
            </fieldset>
            <button type="submit" hidden />
          </form>
        )}

        {phase === 'qr' && (
          <div className="tg-qr-step">
            {qrUrl ? <QrCode value={qrUrl} /> : <div className="tg-qr tg-qr-wait" role="status">{t('Preparing the code…')}</div>}
            <div className="stack-sm">
              <ol className="tg-howto-list">
                <li>{t('Open Telegram on your phone.')}</li>
                <li>{t('Settings -> Devices -> Link Desktop Device.')}</li>
                <li>{t('Point the camera at this code.')}</li>
              </ol>
              <p className="muted small tg-refresh"><RefreshCw aria-hidden />{t('The code refreshes by itself. Keep this window open.')}</p>
              {pollFail >= 3 && (
                <Notice tone="error" title={t('The connection to the service is failing.')} action={<Button variant="secondary" size="sm" onClick={() => setPollFail(0)}>{t('Try again')}</Button>}>
                  {t('Still trying in the background.')}
                </Notice>
              )}
              {stepErr && <Notice tone="warn">{stepErr}</Notice>}
            </div>
          </div>
        )}

        {phase === 'phone' && (
          <form className="stack-sm" autoComplete="off" onSubmit={(e) => { e.preventDefault(); if (phone.trim() && wait === 0) void step((id) => tgAccounts.phone(id, phone.trim()), () => setPhone('')) }}>
            <Field label={t('Phone number')} required error={stepErr} hint={t('With the country code, for example +98…')}>
              <TextInput ltr ref={inputRef} data-initial="" type="tel" inputMode="tel" value={phone} autoComplete="off" onChange={(e) => setPhone(e.target.value)} />
            </Field>
            <button type="button" className="tg-link" disabled={busy} onClick={() => void step((id) => tgAccounts.qr(id))}>{t('I will scan a QR code instead')}</button>
            <button type="submit" hidden />
          </form>
        )}

        {phase === 'code' && (
          <form className="stack-sm" autoComplete="off" onSubmit={(e) => { e.preventDefault(); if (code.trim() && wait === 0) void step((id) => tgAccounts.code(id, code.trim()), () => setCode('')) }}>
            <Field label={t('The code Telegram sent')} required error={stepErr} hint={t('It arrives inside the Telegram app (the «Telegram» chat), not by SMS.')}>
              <TextInput ltr ref={inputRef} data-initial="" inputMode="numeric" value={code} autoComplete="off" onChange={(e) => setCode(e.target.value)} />
            </Field>
            <button type="submit" hidden />
          </form>
        )}

        {phase === 'password' && (
          <form className="stack-sm" autoComplete="off" onSubmit={(e) => { e.preventDefault(); if (password && wait === 0) void step((id) => tgAccounts.password(id, password), () => setPassword('')) }}>
            <Field label={t('Two-step password')} required error={stepErr} hint={t('This account has a two-step password. It is sent once and not kept.')}>
              <SecretInput ref={inputRef} data-initial="" value={password} onChange={(e) => setPassword(e.target.value)} />
            </Field>
            <button type="submit" hidden />
          </form>
        )}

        {phase === 'done' && (
          <div className="tg-done" role="status">
            <span className="tg-done-icon"><Check aria-hidden /></span>
            <h3>{t('The account is added')}</h3>
            <p><bdi dir="ltr">{display || created}</bdi></p>
            <p className="muted small">{t('No service may use it yet. Open the account and choose who may use it (callers).')}</p>
          </div>
        )}

        {phase === 'failed' && (
          <Notice tone="error" title={t('The login did not finish')}>
            {failMsg || t('That did not work. Try again.')}
          </Notice>
        )}
      </div>
    </Dialog>
  )
}

