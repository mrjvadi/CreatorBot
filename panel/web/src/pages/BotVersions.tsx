import { useEffect, useRef, useState } from 'react'
import { PackageCheck } from 'lucide-react'
import { ApiError, botVersions, formKey, type BotVersions } from '../api'
import { useT } from '../i18n'
import { Button, Dialog, ErrorState, Field, Notice, Skeleton, useToast } from '../ui'
import { useApiError, useLive } from './customer'

const reasons: Record<string, string> = {
  same_version: 'Already running',
  below_schema_floor: 'Incompatible with the current database',
  below_security_floor: 'Blocked for security',
  not_prepared_on_server: 'Still being prepared on this server',
  change_in_progress: 'A version change is already in progress',
  daily_limit: 'Daily version change limit reached',
  instance_not_running: 'The bot must be running to change versions',
  unknown_version: 'This version is no longer available',
  version_withdrawn: 'This version was set aside',
}

export function BotVersionsDialog({ id, onClose, onChanged }: { id: string; onClose: () => void; onChanged: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const errText = useApiError()
  const [state, reload, set] = useLive(() => botVersions.list(id), [id], (data) => !!data.in_flight)
  const [choice, setChoice] = useState({ id: '', key: '' })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const data = state.state === 'ok' ? state.data : undefined
  const target = data?.versions.find((version) => version.id === choice.id)
  const completed = data?.last?.rollout
  const sawFlight = useRef(false)
  if (data?.in_flight) sawFlight.current = true
  const justDone = sawFlight.current && !data?.in_flight && data?.last?.state === 'done'
  useEffect(() => {
    if (completed) onChanged()
  }, [completed, onChanged])

  async function submit() {
    if (busy || !target?.installable || data?.in_flight) return
    setBusy(true)
    setError('')
    try {
      set(await botVersions.change(id, target.id, choice.key))
      setChoice({ id: '', key: '' })
      toast('ok', t('Version change requested'))
    } catch (e) {
      const reason = e instanceof ApiError ? reasons[e.reason] : undefined
      setError(reason ? t(reason) : errText(e))
      reload()
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open onClose={() => { if (!busy) onClose() }} title={t('Change bot version')} icon={PackageCheck}
      actions={<>
        <Button variant="secondary" disabled={busy} onClick={onClose}>{t('Close')}</Button>
        <Button disabled={busy || justDone || !target?.installable || !!data?.in_flight} onClick={submit}>{t('Install selected version')}</Button>
      </>}>
      {state.state === 'loading' && <Skeleton.Page />}
      {state.state === 'error' && <ErrorState title={t('Versions could not be loaded')} error={state.error} onRetry={reload} />}
      {data && <div className="dlg-stack">
        <p>{t('Running version')} <bdi className="mono">{data.current.version}</bdi></p>
        <WithdrawnCurrent current={data.current} />
        {data.in_flight && <Notice tone="info">{t('The bot is being updated to version {v}.', { v: data.in_flight.to.version })}</Notice>}
        {justDone && <Notice tone="ok">{t('Version {v} installed', { v: data.current.version })}</Notice>}
        {!data.in_flight && !justDone && data.last && data.last.state !== 'done' && <Notice tone="warn">{t('The last version change did not complete.')}</Notice>}
        {!justDone && <Field label={t('Choose the target version')}>
          <select value={choice.id} disabled={busy || !!data.in_flight} onChange={(e) => {
            setChoice({ id: e.target.value, key: formKey() })
            setError('')
          }}>
            <option value="">{t('Choose the target version')}</option>
            {data.versions.map((version) => (
              <option key={version.id} value={version.id} disabled={!version.installable}>
                {version.version}{version.state === 'dev' ? ' · ' + t('Test version') : ''}{version.installable ? '' : ' · ' + t(reasons[version.reason ?? ''] ?? 'This version is no longer available')}
              </option>
            ))}
          </select>
        </Field>}
        {target?.notes && <p className="hint">{target.notes}</p>}
        {target?.downgrade && <Notice tone="warn">{t('This version is older. Features added since then may be unavailable.')}</Notice>}
        {target?.installable && <p className="hint">{t('The bot may be offline briefly during installation.')}</p>}
        {error && <Notice tone="error">{error}</Notice>}
      </div>}
    </Dialog>
  )
}

// WithdrawnCurrent tells the owner that the release their bot runs was set
// aside by the platform, with the platform's reason, and what to do.
function WithdrawnCurrent({ current }: { current: BotVersions['current'] }) {
  const { t } = useT()
  if (current.state !== 'withdrawn') return null
  return (
    <Notice tone="warn" title={t('This version was set aside; choose another version')}>
      {current.withdrawn_reason ? t('Reason: {r}', { r: current.withdrawn_reason }) : t('The bot keeps running, but this version has a problem.')}
    </Notice>
  )
}

// WithdrawnBanner is the same word on the bot page, without opening the
// dialog. It is a hint only: if the versions cannot be loaded it shows nothing.
export function WithdrawnBanner({ id }: { id: string }) {
  const [state] = useLive(() => botVersions.list(id), [id])
  return state.state === 'ok' ? <WithdrawnCurrent current={state.data.current} /> : null
}
