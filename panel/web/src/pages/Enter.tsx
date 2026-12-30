import { useEffect, useState } from 'react'
import { useT } from '../i18n'
import { Button, LinkButton, Notice } from '../ui'
import { AuthShell } from './AuthShell'

// /enter/<public id>#<token>: the page a one-time entry link opens. The token
// is in the fragment, so no server ever saw it; it is taken out of the address
// bar at once and posted here, and on success the hub has set a cookie good for
// this bot's panel only and we go there.

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/

// Read once, when the page mounts (never at import: that would wipe the hash
// of every other page).
function read() {
  const bot = window.location.pathname.replace(/^\/enter\//, '').replace(/\/$/, '')
  const token = window.location.hash.slice(1)
  window.history.replaceState(null, '', window.location.pathname)
  return { bot, token }
}
let cached: { bot: string; token: string } | null = null
const link = () => (cached ??= read())

export function EnterPage() {
  const { t } = useT()
  const L = link()
  const [state, setState] = useState<'working' | 'expired' | 'busy' | 'failed'>('working')

  useEffect(() => {
    if (!UUID.test(L.bot) || !L.token) {
      setState('expired')
      return
    }
    let live = true
    fetch('/auth/enter', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token: L.token, bot: L.bot }),
    })
      .then((r) => {
        if (!live) return
        if (r.ok) window.location.replace('/bots/' + L.bot + '/')
        else setState(r.status === 429 ? 'busy' : r.status === 401 || r.status === 404 ? 'expired' : 'failed')
      })
      .catch(() => live && setState('failed'))
    return () => {
      live = false
    }
  }, [])

  return (
    <AuthShell>
      <h2>{t(state === 'working' ? 'Opening the bot panel…' : 'Sign in')}</h2>
      {state === 'working' && (
        <p className="auth-working" role="status">
          <span className="spin-ring" aria-hidden />
          <span className="sr">{t('Opening the bot panel…')}</span>
        </p>
      )}
      {state !== 'working' && (
        <>
          <Notice tone="error" title={t(state === 'expired' ? 'This link has expired or was already used' : state === 'busy' ? 'Too many attempts' : 'The panel could not be opened')}>
            {t(state === 'expired' ? 'A sign-in link works once and for ten minutes. Sign in normally, or make a new link from the bot’s page.' : state === 'busy' ? 'Try again in a minute.' : 'Try again.')}
          </Notice>
          <LinkButton href={'/login?next=' + encodeURIComponent(UUID.test(L.bot) ? '/bots/' + L.bot + '/' : '/')} variant="primary" block>
            {t('Sign in')}
          </LinkButton>
          {state !== 'expired' && <Button variant="secondary" block onClick={() => window.location.reload()}>{t('Try again')}</Button>}
        </>
      )}
    </AuthShell>
  )
}
