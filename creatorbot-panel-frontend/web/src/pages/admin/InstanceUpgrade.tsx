import { useEffect, useRef, useState } from 'react'
import { Rocket } from 'lucide-react'
import { adminVersions, ApiError, newIntent, type Instance, type ProductVersions } from '../../api'
import { useT } from '../../i18n'
import { Button, Confirm, DateText, Dialog, Field, Notice, Select, Skeleton, Switch, useToast } from '../../ui'
import { Link } from '../../lib'
import { useFail, useLive } from './shared'
import { ItemChip, reasonText } from './versionParts'

// The single-instance upgrade and rollback of the operator's bots list
// (operator-versions.md §2.7). Each opens one dialog; the page behind keeps its state.

const reasonOf = (e: unknown) => (e instanceof ApiError ? e.reason : '')

export function UpgradeDialog({ inst, onClose, onDone }: { inst: Instance | null; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const l = useLive(() => (inst ? adminVersions.list() : Promise.resolve({ items: [] as ProductVersions[] })), [inst?.id])
  const product = l.data?.items.find((p) => p.product === inst?.product)
  const released = (product?.versions ?? []).filter((v) => v.released)
  const [to, setTo] = useState('')
  const [down, setDown] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [started, setStarted] = useState<string | null>(null)
  const intent = useRef('')
  useEffect(() => {
    if (inst) {
      intent.current = newIntent()
      setDown(false)
      setErr(null)
      setStarted(null)
    }
  }, [inst])
  useEffect(() => {
    if (inst && product) setTo((released.find((v) => v.version === inst.plan_version && v.version !== inst.version) ?? released.find((v) => v.latest && v.version !== inst.version) ?? released.find((v) => v.version !== inst.version))?.version ?? '')
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [inst?.id, l.data])
  // "older" follows the list's order (newest first): a version after the running one is older.
  const names = released.map((v) => v.version)
  const older = !!inst && to !== '' && names.indexOf(to) > names.indexOf(inst.version) && names.indexOf(inst.version) >= 0

  async function go() {
    if (!inst || !to) return setErr(t('Choose the target version'))
    setBusy(true)
    setErr(null)
    try {
      const r = await adminVersions.upgrade(inst.id, to, intent.current, older && down)
      toast('ok', t('The update of this bot has started'))
      setStarted(r.id)
      onDone()
    } catch (e) {
      const k = reasonOf(e)
      if (k) setErr(reasonText(t, k))
      else fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog
      open={!!inst}
      onClose={onClose}
      title={t('Update {name}', { name: inst ? inst.title || '@' + inst.username : '' })}
      icon={Rocket}
      actions={
        started ? (
          <>
            <Link to={'/admin/versions?rollout=' + encodeURIComponent(started)} className="btn btn-secondary" onClick={onClose}>{t('View')}</Link>
            <Button onClick={onClose}>{t('Close')}</Button>
          </>
        ) : (
          <>
            <Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button>
            <Button loading={busy} disabled={!to} onClick={() => void go()}>{t('Update')}</Button>
          </>
        )
      }
    >
      {inst && (
        <div className="stack-sm">
          <p>{t('The bot is down for a few seconds, and goes back by itself if the new version does not work.')}</p>
          <p className="muted small">{t('Running now')}: <bdi dir="ltr" className="mono">{inst.version}</bdi></p>
          {l.loading ? <Skeleton.List rows={1} /> : l.error ? <Notice tone="error">{t('Something went wrong. Try again.')}</Notice> : (
            <>
              {err && <Notice tone="error">{err}</Notice>}
              <Field label={t('To version')} required>
                <Select data-initial="" value={to} onChange={(e) => setTo(e.target.value)}>
                  {released.filter((v) => v.version !== inst.version).map((v) => (
                    <option key={v.id} value={v.version}>{v.version}{v.latest ? ' · ' + t('Latest') : ''}</option>
                  ))}
                </Select>
              </Field>
              {older && <Switch checked={down} onChange={setDown} label={t('Allow an older version')} hint={t('This version is older than the one running.')} />}
            </>
          )}
        </div>
      )}
    </Dialog>
  )
}

export function RollbackConfirm({ inst, onClose, onDone }: { inst: Instance | null; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const intent = useRef('')
  useEffect(() => {
    if (inst) {
      intent.current = newIntent()
      setErr(null)
    }
  }, [inst])
  async function go() {
    if (!inst) return
    setBusy(true)
    try {
      await adminVersions.rollback(inst.id, intent.current)
      toast('ok', t('Going back has started'))
      onDone()
    } catch (e) {
      const k = reasonOf(e)
      if (k) setErr(reasonText(t, k))
      else fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Confirm
      open={!!inst}
      onClose={onClose}
      onConfirm={() => void go()}
      busy={busy}
      title={t('Go back to the previous version?')}
      consequence={inst ? t('{name} goes from {a} back to {b}. It is down for a few seconds.', { name: inst.title || '@' + inst.username, a: inst.version, b: inst.prev_version ?? '' }) : ''}
      body={err ? <Notice tone="error">{err}</Notice> : undefined}
      confirmLabel={t('Go back')}
    />
  )
}

// The versions block of the bot-details dialog.
export function VersionFacts({ i }: { i: Instance }) {
  const { t } = useT()
  const u = i.upgrade
  return (
    <>
      <dt>{t('Running version')}</dt>
      <dd><bdi dir="ltr" className="mono">{i.version}</bdi></dd>
      {i.plan_version && i.plan_version !== i.version && (
        <>
          <dt>{t('Plan version')}</dt>
          <dd><bdi dir="ltr" className="mono">{i.plan_version}</bdi></dd>
        </>
      )}
      {i.prev_version && (
        <>
          <dt>{t('Previous version')}</dt>
          <dd><bdi dir="ltr" className="mono">{i.prev_version}</bdi></dd>
        </>
      )}
      {u && (
        <>
          <dt>{t('Last update')}</dt>
          <dd>
            <ItemChip s={u.state} /> <bdi dir="ltr" className="mono">{u.target}</bdi> · <DateText iso={u.at} style="relative" />
            {u.reason && <span className="muted small vr-fact-reason">{reasonText(t, u.reason)}</span>}
            {u.rollout && <Link to={'/admin/versions?rollout=' + encodeURIComponent(u.rollout)}>{t('View')}</Link>}
          </dd>
        </>
      )}
    </>
  )
}
