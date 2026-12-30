import { useEffect, useRef, useState } from 'react'
import { Eye, EyeOff, Replace } from 'lucide-react'
import { ApiError, botSwap, formKey, type BotSwapState, type SwapPreflight } from '../api'
import { useT } from '../i18n'
import { n } from '../lib'
import { Button, Dialog, ErrorState, Field, Notice, Skeleton } from '../ui'
import { useApiError, useLive } from './customer'
import '../styles/pages/botswap.css'

// Refusals of POST /api/instances/<id>/token, by `reason`.
const reasons: Record<string, string> = {
  bad_token: 'Telegram did not accept this token',
  bot_already_active: 'This bot is already used on the platform',
  swap_in_progress: 'A bot swap is already in progress',
  swap_limit: 'You can replace the bot at most 3 times a day',
  instance_not_running: 'The bot must be running to be replaced',
  change_in_progress: 'A version change is running; try again after it finishes',
  not_prepared_on_server: 'This server is not ready for a bot swap yet',
  swap_unavailable: 'Bot swap is not available right now',
  not_owner: 'Only the owner of the bot can replace it',
}

const phases: Record<string, string> = {
  stopping: 'Stopping the old bot',
  starting: 'Starting the new bot',
  verifying: 'Checking that the new bot is healthy',
}

export function BotSwapDialog({ id, panel, onClose, onChanged }: { id: string; panel: string; onClose: () => void; onChanged: () => void }) {
  const { t } = useT()
  const errText = useApiError()
  const [state, reload, set] = useLive(() => botSwap.state(id), [id], (d: BotSwapState) => !!d.in_flight, 3000)
  const [token, setToken] = useState('')
  const [show, setShow] = useState(false)
  const [pre, setPre] = useState<SwapPreflight | null>(null)
  const [checking, setChecking] = useState(false)
  const [sent, setSent] = useState(false)
  const [ack, setAck] = useState(false)
  const [error, setError] = useState('')
  const key = useRef(formKey())
  const data = state.state === 'ok' ? state.data : undefined
  const inFlight = !!data?.in_flight
  const finished = data?.last?.state
  const wasRunning = useRef(false)
  if (inFlight) wasRunning.current = true
  useEffect(() => {
    if (wasRunning.current && !inFlight && data) onChanged()
  }, [inFlight, data, onChanged])
  // The token never outlives the dialog: it is state only, cleared on unmount.
  useEffect(() => () => { setToken('') }, [])

  const ok = !!pre?.valid && !checking
  const storage = pre?.storage
  const files = pre?.files
  const storageWarn = !!pre?.valid && !pre.same_bot && (storage?.on === false || (files?.lost ?? 0) > 0 || (storage?.on && storage.bot_ok === false))
  const badLocks = (pre?.locks ?? []).filter((l) => !l.ok)

  function edit(v: string) {
    setToken(v)
    setPre(null)
    setAck(false)
    setError('')
  }

  async function check() {
    const v = token.trim()
    if (!v || checking) return
    setChecking(true)
    setError('')
    setPre(null)
    setAck(false)
    try {
      setPre(await botSwap.preflight(id, v))
    } catch (e) {
      if (e instanceof ApiError && e.status === 403) setError(t('Only the owner of the bot can replace it'))
      else if (e instanceof ApiError && e.status === 429) setError(t('Too many checks. Wait a minute and try again.'))
      else if (e instanceof ApiError && (e.status === 404 || e.status === 405)) setError(t('This bot runs an older version. Update it first (Change version), then replace it.'))
      else setError(errText(e))
    } finally {
      setChecking(false)
    }
  }

  async function submit() {
    const v = token.trim()
    if (!ok || !ack || sent || !v) return
    setSent(true)
    setToken('') // gone from state as soon as the request is on its way
    setShow(false)
    setError('')
    try {
      set(await botSwap.change(id, v, key.current))
    } catch (e) {
      const reason = e instanceof ApiError ? reasons[e.reason] : undefined
      setError(reason ? t(reason) : errText(e))
      setPre(null)
      setAck(false)
      key.current = formKey()
      setSent(false)
      reload()
    }
  }

  const justDone = wasRunning.current && !inFlight && finished === 'done'
  const close = () => { setToken(''); onClose() }
  const busy = checking || (sent && !error)
  const showForm = !!data && !inFlight && !(sent && !error) && !justDone

  return (
    <Dialog open onClose={() => { if (!inFlight) close() }} title={t('Replace the bot')} icon={Replace}
      actions={<>
        <Button variant="secondary" disabled={checking} onClick={close}>{t('Close')}</Button>
        {showForm && <Button variant="danger-solid" disabled={!ok || !ack || busy} onClick={submit}>{t('Replace the bot')}</Button>}
      </>}>
      {state.state === 'loading' && <Skeleton.Page />}
      {state.state === 'error' && <ErrorState title={t('Bot swap status could not be loaded')} error={state.error} onRetry={reload} />}
      {data && inFlight && data.in_flight && (
        <div className="sw-live" role="status" aria-live="polite">
          <Notice tone="info">
            {t('Replacing @{from} with @{to}. Please keep this page open.', { from: data.in_flight.from_username ?? data.username, to: data.in_flight.to_username ?? '…' })}
          </Notice>
          <p className="hint">{t(phases[data.in_flight.phase ?? ''] ?? 'In progress')}…</p>
        </div>
      )}
      {data && !inFlight && sent && !error && (
        <Notice tone="info">{t('Request sent. Waiting for the bot to switch…')}</Notice>
      )}
      {data && justDone && <Notice tone="ok">{t('The bot was replaced; now it is @{to}', { to: data.last?.to_username ?? data.username })}</Notice>}
      {data && showForm && <div className="dlg-stack">
        {finished === 'rolled_back' && <Notice tone="warn">
          {t('The new bot did not start, so the old bot was turned back on with its previous token.')}{' '}
          {data.last?.reason === 'config_invalid' ? t('Telegram rejected the new token.') : t('The new bot did not come up healthy.')}
        </Notice>}
        {finished === 'failed' && <Notice tone="error">{t('The bot swap failed. The old token is still the saved one. Please contact support.')}</Notice>}
        <p className="hint">{t('Replacements today: {used} of {limit}', { used: n(data.changes_used), limit: n(data.changes_limit) })}</p>

        <ol className="sw-steps">
          <li>{t('Open @BotFather in Telegram and send /newbot.')}</li>
          <li>{t('Choose a name and a username for the new bot.')}</li>
          <li>{t('Copy the token BotFather gives you and paste it below.')}</li>
        </ol>
        <Field label={t('New bot token')}>
          <div className="sw-token">
            <input type={show ? 'text' : 'password'} dir="ltr" value={token} autoComplete="off" autoCorrect="off" autoCapitalize="off" spellCheck={false}
              name="new-bot-token" data-lpignore="true" disabled={busy} onChange={(e) => edit(e.target.value)} />
            <Button size="sm" variant="ghost" icon={show ? EyeOff : Eye} onClick={() => setShow(!show)} aria-label={show ? t('Hide') : t('Show')}>{''}</Button>
          </div>
        </Field>
        <Button variant="secondary" disabled={!token.trim() || checking} onClick={check}>{checking ? t('Checking…') : t('Check')}</Button>
        {error && <Notice tone="error">{error}</Notice>}

        {pre && !pre.valid && <Notice tone="error">
          {pre.reason === 'unreachable' ? t('Telegram could not be reached to check this token. Try again in a moment.') : t('This token is not valid. Copy it again from @BotFather.')}
        </Notice>}

        {pre?.valid && <>
          {storageWarn && <Notice tone="warn" title={t('Read this before replacing')}
            action={<a className="btn btn-secondary btn-sm" href={panel + '#/backup'}>{t('Open storage settings')}</a>}>
            {storage?.on === false && <p>{t('The storage channel is off. Files that have no copy in a storage channel are lost when the bot is replaced.')}</p>}
            {(files?.lost ?? 0) > 0 && <p>{t('{lost} files have no copy and will be lost.', { lost: n(files?.lost ?? 0) })}</p>}
            {storage?.on && storage.bot_ok === false && <p>{t('Make the new bot an admin of the storage channel, with permission to post, then check again.')}</p>}
            <Button size="sm" variant="secondary" disabled={checking} onClick={check}>{t('Check again')}</Button>
          </Notice>}
          <div className="sw-sum">
            {pre.same_bot
              ? <p>{t('This is the same bot (@{u}) with a new token. Nothing is lost.', { u: pre.username ?? '' })}</p>
              : <p>{t('The new bot is @{u}.', { u: pre.username ?? '' })}</p>}
            {!pre.same_bot && files && files.total > 0 && <p>{t('Of {total} files, {kept} move over and {lost} are lost.', { total: n(files.total), kept: n(files.kept), lost: n(files.lost) })}</p>}
          </div>
          {badLocks.length > 0 && <Notice tone="warn" title={t('The new bot must be an admin of these channels')}>
            <ul className="sw-locks">{badLocks.map((l, i) => <li key={i}>{l.title || l.chat}</li>)}</ul>
          </Notice>}
          <Notice tone="warn" title={t('Before you confirm')}>
            <ul className="sw-notes">
              <li>{t('Old t.me links to the old bot stop working.')}</li>
              <li>{t('Every user must press Start in the new bot.')}</li>
              <li>{t('The new bot must be an admin of your channels (storage channel and force-join or lock channels).')}</li>
            </ul>
          </Notice>
          <label className="sw-ack">
            <input type="checkbox" checked={ack} onChange={(e) => setAck(e.target.checked)} />
            <span>{t('I understand')}</span>
          </label>
        </>}
      </div>}
    </Dialog>
  )
}
