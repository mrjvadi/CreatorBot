import { useState } from 'react'
import { AlertTriangle, Rocket, Wrench } from 'lucide-react'
import { adminVersions, newIntent, type ProductVersions, type VersionInfo, type VersionKind, type VersionLine } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { Button, Dialog, Field, Notice, Select, Switch, useToast } from '../../ui'
import { useFail } from './shared'
import { kindAllowed, kindEditable, otherLines, uncoveredLines } from './versionKind'

export const KIND_WORD: Record<VersionKind, string> = { feature: 'New features', fix: 'Bug fix', security: 'Security' }

/** The release type, selectable until the version has been released. */
export function KindSelect({ v, reload }: { v: VersionInfo; reload: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const [busy, setBusy] = useState(false)
  if (!kindEditable(v)) return null
  async function set(kind: VersionKind) {
    setBusy(true)
    try {
      await adminVersions.setKind(v.id, kind, newIntent())
      toast('ok', t('The release type was saved'))
      reload()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="vr-kind">
      <Field label={t('Release type')} hint={t(kindHint(v.kind!))}>
        <Select value={v.kind} disabled={busy} onChange={(e) => void set(e.target.value as VersionKind)}>
          {(Object.keys(KIND_WORD) as VersionKind[]).map((k) => (
            <option key={k} value={k} disabled={!kindAllowed(v, k)}>{t(KIND_WORD[k])}</option>
          ))}
        </Select>
      </Field>
    </div>
  )
}

function kindHint(kind: VersionKind) {
  if (kind === 'fix') return 'Installed by itself on older bots of the same line. Fixed once released.'
  if (kind === 'security') return 'Forced on every bot; releasing it raises the security floor.'
  return 'Each owner decides when to install it.'
}

function LineList({ lines }: { lines: VersionLine[] }) {
  const { t } = useT()
  return (
    <ul className="vr-lines">
      {lines.map((l) => (
        <li key={l.line || 'other'}>
          {l.line ? <bdi dir="ltr" className="mono">{l.line}</bdi> : <span>{t('Other names')}</span>}
          <span>{t('{n} running bots', { n: n(l.running) })}</span>
        </li>
      ))}
    </ul>
  )
}

/** The switch of a product and the lines no fix covers. */
export function AutoFixes({ p, reload }: { p: ProductVersions; reload: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const [busy, setBusy] = useState(false)
  if (p.auto_fixes === undefined) return null
  async function set(on: boolean) {
    setBusy(true)
    try {
      await adminVersions.setAutoFixes(p.product, on, newIntent())
      toast('ok', on ? t('Bug fixes are installed automatically') : t('Automatic installation is off'))
      reload()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  const bare = uncoveredLines(p)
  return (
    <div className="vr-auto">
      <Switch checked={p.auto_fixes} disabled={busy} onChange={(on) => void set(on)} label={t('Install bug fixes automatically')}
        hint={t('Operator bots first, then one bot, then batches. The first failure stops it.')} />
      {bare.length > 0 && (
        <div className="vr-uncovered">
          <p className="muted small"><AlertTriangle aria-hidden /> {t('Lines with no bug-fix release')}</p>
          <LineList lines={bare} />
        </div>
      )}
    </div>
  )
}

/** Asked before a fix is released: releasing it starts installing it. */
export function ReleaseFixDialog({ p, v, open, busy, onClose, onConfirm }: {
  p: ProductVersions; v: VersionInfo; open: boolean; busy: boolean; onClose: () => void; onConfirm: () => void
}) {
  const { t } = useT()
  const others = otherLines(p, v)
  const off = p.auto_fixes === false
  return (
    <Dialog open={open} onClose={onClose} title={t('Release bug fix {v}', { v: v.version })} icon={Wrench}
      actions={<><Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button><Button icon={Rocket} loading={busy} onClick={onConfirm}>{t('Release the fix')}</Button></>}>
      <div className="stack-sm">
        {off ? (
          <Notice tone="warn">{t('Automatic installation is off for this product, so no bot is updated until you turn it on.')}</Notice>
        ) : (
          <p className="vr-auto-count">{t('It will be installed automatically on {n} bots.', { n: n(v.auto_install ?? 0) })}</p>
        )}
        <p className="muted small">{t('The release type cannot be changed afterwards.')}</p>
        {others.length > 0 && (
          <div>
            <p className="small">{t('Bots on other lines are not covered:')}</p>
            <LineList lines={others} />
          </div>
        )}
      </div>
    </Dialog>
  )
}
