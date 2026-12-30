import { useEffect, useRef, useState, type FormEvent } from 'react'
import { LayoutGrid, Send } from 'lucide-react'
import { api, type Config } from '../api'
import { LangSwitch, useT } from '../i18n'
import { describe, useLoad } from '../lib'
import { Button, ErrorState, Field, LinkButton, Notice, TextInput, ThemeToggle } from '../ui'

// Sign-in. The Telegram widget is the way in; when its script cannot load
// (common behind filtering) the person is offered a one-time link from the hub
// bot instead, so the page never ends in a blank gap.

function safeNext(next: string | null): string {
  if (!next?.startsWith('/') || next.startsWith('//') || /[\\\u0000-\u0020\u007f]/.test(next)) return '/'
  return new URL(next, window.location.origin).origin === window.location.origin ? next : '/'
}

const LINK_ERRORS: Record<string, string> = {
  link_expired: 'The sign-in link has expired. Get a new one from the bot.',
  link_used: 'This sign-in link was already used. Get a new one from the bot.',
  link_invalid: 'This sign-in link is not valid. Get a new one from the bot.',
}

// These links keep the bearer token out of HTTP request URLs. Remove it from
// browser history before rendering, and keep it only in this page's memory.
function readCreatorLink() {
  if (window.location.pathname !== '/login') return null
  const hash = new URLSearchParams(window.location.hash.slice(1))
  const mode = hash.has('enroll') ? 'enroll' : hash.has('login') ? 'login' : null
  if (!mode) return null
  const token = hash.get(mode) ?? ''
  window.history.replaceState(null, '', window.location.pathname + window.location.search)
  return { mode, token }
}

const creatorLink = readCreatorLink()

export function LoginPage() {
  const { t } = useT()
  const [cfg, reload] = useLoad<Config>(() => api.config(), [])
  const params = new URLSearchParams(window.location.search)
  const next = safeNext(params.get('next'))
  const err = params.get('error')
  const passwordMode = params.get('method') === 'password'
  const [failed, setFailed] = useState(false)
  const [attempt, setAttempt] = useState(0)

  const botLink = cfg.state === 'ok' && cfg.data.login_link && cfg.data.hub_bot_username ? `https://t.me/${cfg.data.hub_bot_username}?start=login` : ''

  return (
    <div className="login-page">
      <div className="login-corner">
        <LangSwitch />
        <ThemeToggle />
      </div>
      <main className="login-main" id="main">
        <div className="login-brand">
          <span className="brand-mark">
            <LayoutGrid size={22} aria-hidden />
          </span>
          <h1>{t('Bot platform')}</h1>
          <p>{t('Rent and manage Telegram bots in a few minutes.')}</p>
        </div>

        <div className="login-card">
          <h2>{t(creatorLink?.mode === 'enroll' ? 'Set panel password' : 'Sign in')}</h2>
          {err && (
            <Notice tone="error">
              {t(LINK_ERRORS[err] ?? 'Sign-in did not work. Try again.')}
            </Notice>
          )}
          {cfg.state === 'loading' && <div className="skeleton login-skel" aria-label={t('Loading')} />}
          {cfg.state === 'error' && <ErrorState error={describe(cfg.error)} onRetry={reload} />}
          {cfg.state === 'ok' && (creatorLink || passwordMode) && (
            cfg.data.password_login
              ? <PasswordAccess creatorBot={cfg.data.creator_bot_username} next={next} />
              : <Notice tone="error">{t('Password and creatorbot login are unavailable.')}</Notice>
          )}
          {cfg.state === 'ok' && !creatorLink && !passwordMode && (
            <>
              <div className="login-slot">
                <TelegramWidget key={attempt} bot={cfg.data.bot_username} authURL={`${cfg.data.public_url}/auth/telegram?next=${encodeURIComponent(next)}`} onFail={() => setFailed(true)} onOk={() => setFailed(false)} />
              </div>
              {failed && (
                <Notice
                  tone="warn"
                  action={
                    <>
                      <Button
                        variant="secondary"
                        size="sm"
                        onClick={() => {
                          setFailed(false)
                          setAttempt((a) => a + 1)
                        }}
                      >
                        {t('Try again')}
                      </Button>
                      {botLink && (
                        <LinkButton href={botLink} external variant="primary" size="sm" icon={Send}>
                          {t('Sign in through the bot')}
                        </LinkButton>
                      )}
                    </>
                  }
                >
                  {t('The sign-in button did not load. Check your internet connection, or sign in from the Telegram bot.')}
                </Notice>
              )}
              {botLink && !failed && (
                <p className="login-alt">
                  {t('Button not showing?')}{' '}
                  <a href={botLink} target="_blank" rel="noreferrer noopener">
                    {t('Get a sign-in link from the bot')}
                  </a>
                </p>
              )}
            </>
          )}
          {cfg.state === 'ok' && !creatorLink && !passwordMode && cfg.data.password_login && (
            <p className="login-alt">
              <a href={'/login?method=password&next=' + encodeURIComponent(next)}>{t('Sign in with a panel password')}</a>
              {' · '}
              <a href={`https://t.me/${cfg.data.creator_bot_username}?start=panel_login`} rel="noreferrer">{t('Sign in through creatorbot')}</a>
            </p>
          )}
        </div>
      </main>
    </div>
  )
}

function PasswordAccess({ next, creatorBot }: { next: string; creatorBot?: string }) {
  const { t } = useT()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const enroll = creatorLink?.mode === 'enroll'
  const oneTimeLogin = creatorLink?.mode === 'login'
  const passwordURL = '/login?method=password&next=' + encodeURIComponent(next)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy) return
    const values = new FormData(event.currentTarget)
    const password = String(values.get('password') ?? '')
    if (enroll && (Array.from(password).length < 15 || password !== values.get('confirm'))) {
      setError(t(password !== values.get('confirm') ? 'Passwords must match.' : 'Use at least 15 characters.'))
      return
    }
    const endpoint = enroll ? '/auth/password-enroll' : oneTimeLogin ? '/auth/creator-login' : '/auth/password'
    const body = creatorLink ? { token: creatorLink.token, password } : { telegram_id: values.get('telegram_id'), password }
    setBusy(true)
    setError('')
    try {
      const result = await fetch(endpoint, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      })
      if (result.ok) {
        window.location.replace(enroll ? passwordURL : next)
        return
      }
      if (result.status === 401) {
        setError(t(creatorLink ? 'The link is invalid, expired, or already used. Request a fresh link from creatorbot.' : 'The Telegram ID or password is incorrect.'))
      } else if (result.status === 429) {
        setError(t('Too many attempts. Try again later.'))
      } else if (result.status === 400 && enroll) {
        setError(t('Use at least 15 characters and at most 1024 bytes.'))
      } else {
        setError(t('Sign-in did not work. Try again.'))
      }
    } catch {
      setError(t('Sign-in did not work. Try again.'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      {error && <Notice tone="error">{error}</Notice>}
      <form className="login-card-fields" method="post" onSubmit={(event) => void submit(event)}>
        {!creatorLink && (
          <Field label={t('Telegram ID')}>
            <TextInput name="telegram_id" inputMode="numeric" autoComplete="username" ltr required />
          </Field>
        )}
        {!oneTimeLogin && (
          <Field label={t('Panel password')} hint={enroll ? t('Use at least 15 characters.') : undefined}>
            <TextInput name="password" type="password" autoComplete={enroll ? 'new-password' : 'current-password'} maxLength={1024} required />
          </Field>
        )}
        {enroll && (
          <Field label={t('Confirm panel password')}>
            <TextInput name="confirm" type="password" autoComplete="new-password" maxLength={1024} required />
          </Field>
        )}
        <Button type="submit" variant="primary" disabled={busy}>{t(enroll ? 'Save panel password' : 'Sign in')}</Button>
      </form>
      {creatorBot && !oneTimeLogin && (
        <a href={`https://t.me/${creatorBot}?start=panel_password`} rel="noreferrer">{t('Get a password setup link from creatorbot')}</a>
      )}
      <a href={'/login?next=' + encodeURIComponent(next)}>{t('Back to sign-in options')}</a>
    </>
  )
}

// TelegramWidget mounts Telegram's Login Widget: a real script element that
// replaces itself with an iframe. It reports failure when the script errors
// or no iframe has appeared after a few seconds.
function TelegramWidget({ bot, authURL, onFail, onOk }: { bot: string; authURL: string; onFail: () => void; onOk: () => void }) {
  const [host, setHost] = useState<HTMLDivElement | null>(null)
  const [ready, setReady] = useState(false)
  const [dead, setDead] = useState(false)
  const cb = useRef({ onFail, onOk })
  cb.current = { onFail, onOk }
  useEffect(() => {
    if (!host) return
    const s = document.createElement('script')
    s.src = 'https://telegram.org/js/telegram-widget.js?22'
    s.async = true
    s.setAttribute('data-telegram-login', bot)
    s.setAttribute('data-size', 'large')
    s.setAttribute('data-radius', '10')
    s.setAttribute('data-auth-url', authURL)
    s.setAttribute('data-request-access', 'write')
    s.onerror = () => {
      setDead(true)
      cb.current.onFail()
    }
    const check = () => {
      if (host.querySelector('iframe')) {
        setReady(true)
        cb.current.onOk()
        return true
      }
      return false
    }
    const mo = new MutationObserver(() => {
      check()
    })
    mo.observe(host, { childList: true, subtree: true })
    host.appendChild(s)
    const timer = window.setTimeout(() => {
      if (!check()) {
        setDead(true)
        cb.current.onFail()
      }
    }, 6000)
    return () => {
      window.clearTimeout(timer)
      mo.disconnect()
      host.replaceChildren()
    }
  }, [host, bot, authURL])
  return (
    <>
      {!ready && !dead && <div className="skeleton login-skel" aria-hidden />}
      <div ref={setHost} className={'login-widget' + (ready ? ' ready' : '')} />
    </>
  )
}
