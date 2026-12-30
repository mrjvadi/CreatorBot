import { useEffect, useRef, useState } from 'react'
import { ArrowLeftRight } from 'lucide-react'
import { adminVersions, newIntent, type ProductVersions, type VersionInfo, type VersionPlan } from '../../api'
import { useT } from '../../i18n'
import { Button, Dialog, Field, Notice, Select, useToast } from '../../ui'
import { useFail } from './shared'
import { moveTargets } from './versionState'

/**
 * Plans that still sell a version block hiding it. This moves them, one by
 * one, to another released version, right where the block was met. Running
 * bots keep their version; only new purchases follow the plan.
 */
export function PlanMoveDialog({ open, p, v, plans, onClose, onMoved }: {
  open: boolean; p: ProductVersions; v: VersionInfo; plans: VersionPlan[]; onClose: () => void; onMoved: () => void
}) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const targets = moveTargets(p.versions, v)
  const [to, setTo] = useState('')
  const [busy, setBusy] = useState<string | null>(null)
  const intent = useRef('')
  useEffect(() => {
    if (open) setTo((targets.find((x) => x.latest) ?? targets[0])?.id ?? '')
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  async function move(plan: VersionPlan) {
    intent.current = newIntent()
    setBusy(plan.id)
    try {
      await adminVersions.movePlan(plan.id, to, intent.current)
      toast('ok', t('Plan {p} now sells the other version', { p: plan.title }))
      onMoved()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(null)
    }
  }
  return (
    <Dialog open={open} onClose={onClose} title={t('First move the plans of version {v}', { v: v.version })} icon={ArrowLeftRight}
      actions={<Button variant="secondary" onClick={onClose}>{t('Close')}</Button>}>
      <div className="stack-sm">
        <p>{t('A version cannot be hidden while a plan sells it. Move the plans to another version, then try again.')}</p>
        {targets.length === 0 ? (
          <Notice tone="warn">{t('No other version is shown to customers. Show another version first.')}</Notice>
        ) : (
          <Field label={t('Move to version')}>
            <Select data-initial="" value={to} onChange={(e) => setTo(e.target.value)}>
              {targets.map((x) => <option key={x.id} value={x.id}>{x.version}</option>)}
            </Select>
          </Field>
        )}
        {plans.length === 0 ? (
          <Notice tone="ok">{t('No plan sells this version any more. You can hide it now.')}</Notice>
        ) : (
          <ul className="vr-plan-move">
            {plans.map((pl) => (
              <li key={pl.id}>
                <span>{pl.title}</span>
                <Button size="sm" variant="secondary" loading={busy === pl.id} disabled={!to || targets.length === 0} onClick={() => void move(pl)}>{t('Move this plan')}</Button>
              </li>
            ))}
          </ul>
        )}
        <p className="muted small">{t('Bots that are already running keep their version.')}</p>
      </div>
    </Dialog>
  )
}
