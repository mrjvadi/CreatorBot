import { useRef, useState } from 'react'
import { Eye, EyeOff, Pencil, RotateCcw, Trash2, Ban } from 'lucide-react'
import { adminVersions, ApiError, newIntent, type ProductVersions, type VersionInfo, type VersionState } from '../../api'
import { useT } from '../../i18n'
import { Badge, Button, Dialog, Field, StatusChip, TextInput, Textarea, useToast } from '../../ui'
import { useFail } from './shared'
import { PlanMoveDialog } from './PlanMoveDialog'
import { ReleaseFixDialog } from './VersionFixes'
import { blockingPlans, deleteEffect, hideBlock, rowActions, STATE_TONE } from './versionState'

const STATE_WORD: Record<VersionState, string> = { dev: 'Test (hidden)', released: 'Shown to customers', withdrawn: 'Withdrawn' }

export function StateChip({ state }: { state: VersionState }) {
  const { t } = useT()
  return <StatusChip tone={STATE_TONE[state]}>{t(STATE_WORD[state])}</StatusChip>
}

/** Words for the reasons creator refuses a release command with. */
export function useRefusalText() {
  const { t } = useT()
  const words: Record<string, string> = {
    plans_use_version: 'A plan still sells this version. Move it to another version first.',
    is_security_floor: 'This is the security floor. Publish a newer security version first.',
    bad_transition: 'A set-aside version goes back to test first.',
    label_taken: 'Another version of this product already has this name.',
    bad_label: 'The name must look like 1.2.3',
    reason_required: 'Write the reason',
    rollout_active: 'An update to this version is still open. Finish or stop it first.',
    kind_locked: 'This version was already released, so its type cannot change.',
    fix_needs_semver: 'A bug fix needs a name like 1.2.3.',
    not_prepared_on_server: 'Its database migration has not run on every server yet.',
    below_security_floor: 'It is older than the security floor, so nobody could install it.',
  }
  return (e: unknown) => {
    const w = e instanceof ApiError ? words[e.reason] : undefined
    return w ? t(w) : null
  }
}

export function VersionBadges({ v }: { v: VersionInfo }) {
  const { t } = useT()
  return (
    <>
      <StateChip state={v.state} />
      {v.security && <Badge tone="warn">{t('Security')}</Badge>}
      {v.kind === 'fix' && <Badge tone="ok">{t('Bug fix')}</Badge>}
      {v.is_floor && <Badge tone="neutral">{t('Security floor')}</Badge>}
    </>
  )
}

type Ask = 'withdraw' | 'rename' | 'delete' | 'move' | 'release' | null

/** The row's buttons and the dialogs they open. */
export function VersionActions({ p, v, reload }: { p: ProductVersions; v: VersionInfo; reload: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const refusal = useRefusalText()
  const [ask, setAsk] = useState<Ask>(null)
  const [busy, setBusy] = useState(false)
  const intent = useRef('')
  const a = rowActions(v)
  const block = hideBlock(v)

  const open = (what: Ask) => {
    intent.current = newIntent()
    setAsk(what)
  }
  async function run(go: () => Promise<unknown>, done: string) {
    setBusy(true)
    try {
      await go()
      toast('ok', done)
      setAsk(null)
      reload()
    } catch (e) {
      const r = refusal(e)
      if (r) toast('error', r)
      else fail(e)
    } finally {
      setBusy(false)
    }
  }
  const setState = (to: VersionState, reason: string, done: string) =>
    run(() => adminVersions.setState(v.id, to, reason, intent.current), done)
  // Hiding or withdrawing a version a plan still sells goes to the plan move first.
  const leave = (then: () => void) => (block === 'plans' ? open('move') : then())

  return (
    <div className="vr-actions">
      {a.show && <Button size="sm" variant="secondary" icon={Eye} loading={busy} onClick={() => {
        if (v.kind === 'fix') return open('release')
        intent.current = newIntent()
        void setState('released', '', t('The version is now shown to customers'))
      }}>{t('Show to customers')}</Button>}
      {a.hide && <Button size="sm" variant="secondary" icon={EyeOff} loading={busy} disabled={block === 'floor'}
        onClick={() => leave(() => { intent.current = newIntent(); void setState('dev', '', t('The version is now hidden from customers')) })}>{t('Hide (test)')}</Button>}
      {a.restore && <Button size="sm" variant="secondary" icon={RotateCcw} loading={busy} onClick={() => { intent.current = newIntent(); void setState('dev', '', t('The version is back in test')) }}>{t('Back to test')}</Button>}
      {a.withdraw && <Button size="sm" variant="secondary" icon={Ban} disabled={block === 'floor'}
        onClick={() => leave(() => open('withdraw'))}>{t('Withdraw')}</Button>}
      <Button size="sm" variant="secondary" icon={Pencil} onClick={() => open('rename')}>{t('Rename')}</Button>
      <Button size="sm" variant="secondary" icon={Trash2} onClick={() => open('delete')}>{t('Delete')}</Button>
      {block === 'floor' && <p className="muted small vr-actions-note">{t('This is the security floor. Publish a newer security version first.')}</p>}

      <ReasonDialog open={ask === 'withdraw'} title={t('Set aside version {v}', { v: v.version })} confirm={t('Withdraw')} busy={busy}
        body={t('Nobody can choose it and no new bot gets it. Bots already on it keep running and their owners are told once to move.')}
        onClose={() => setAsk(null)} onSubmit={(reason) => void setState('withdrawn', reason, t('The version was set aside'))} />
      <RenameDialog open={ask === 'rename'} v={v} busy={busy} onClose={() => setAsk(null)}
        onSubmit={(label) => void run(() => adminVersions.setLabel(v.id, label, intent.current), t('The name was changed'))} />
      <ReasonDialog open={ask === 'delete'} title={t('Delete version {v}', { v: v.version })} confirm={deleteEffect(v) === 'delete' ? t('Delete for good') : t('Withdraw')} busy={busy}
        needReason={deleteEffect(v) === 'withdraw'}
        body={deleteBody(t, v, deleteEffect(v))}
        onClose={() => setAsk(null)}
        onSubmit={(reason) => void run(async () => {
          const r = await adminVersions.remove(v.id, reason, intent.current)
          if (r.outcome === 'deleted') toast('ok', t('The version was deleted'))
        }, t('Done'))} />
      <ReleaseFixDialog p={p} v={v} open={ask === 'release'} busy={busy} onClose={() => setAsk(null)}
        onConfirm={() => void setState('released', '', t('The version is now shown to customers'))} />
      <PlanMoveDialog open={ask === 'move'} p={p} v={v} plans={blockingPlans(v)} onClose={() => setAsk(null)} onMoved={reload} />
    </div>
  )
}

function deleteBody(t: ReturnType<typeof useT>['t'], v: VersionInfo, effect: 'delete' | 'withdraw' | 'floor') {
  if (effect === 'delete') return t('Nothing ever used this version, so it will be deleted for good. This cannot be undone.')
  if (effect === 'floor') return t('This is the security floor. Publish a newer security version first.')
  return t('This version was used ({why}), so it is not deleted: it is set aside instead.', { why: usedBy(t, v.delete_block) })
}

function usedBy(t: ReturnType<typeof useT>['t'], block: string | undefined) {
  const words: Record<string, string> = {
    instances: 'a bot ran it', plans: 'a plan sold it', subscriptions: 'a customer bought it', purchases: 'it was bought',
    rollouts: 'it was part of an update', migrations: 'its migration ran', notices: 'owners were told about it', rollback_floor: 'another version depends on it',
  }
  return t(words[block ?? ''] ?? 'it was used')
}

function ReasonDialog({ open, title, body, confirm, busy, needReason = true, onClose, onSubmit }: {
  open: boolean; title: string; body: string; confirm: string; busy: boolean; needReason?: boolean; onClose: () => void; onSubmit: (reason: string) => void
}) {
  const { t } = useT()
  const [reason, setReason] = useState('')
  const [err, setErr] = useState<string | null>(null)
  const go = () => {
    if (needReason && !reason.trim()) return setErr(t('Write the reason'))
    onSubmit(reason.trim())
  }
  return (
    <Dialog open={open} onClose={onClose} danger title={title} icon={Ban}
      actions={<><Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button><Button variant="danger" loading={busy} onClick={go}>{confirm}</Button></>}>
      <div className="stack-sm">
        <p>{body}</p>
        {needReason && (
          <Field label={t('Reason (customers see it)')} required error={err} hint={t('At most 200 characters')}>
            <Textarea data-initial="" rows={2} maxLength={200} value={reason} onChange={(e) => { setReason(e.target.value); setErr(null) }} />
          </Field>
        )}
      </div>
    </Dialog>
  )
}

function RenameDialog({ open, v, busy, onClose, onSubmit }: { open: boolean; v: VersionInfo; busy: boolean; onClose: () => void; onSubmit: (label: string) => void }) {
  const { t } = useT()
  const [label, setLabel] = useState(v.version)
  const [err, setErr] = useState<string | null>(null)
  const go = () => {
    const l = label.trim()
    if (!/^\d+\.\d+\.\d+([-.][0-9A-Za-z.]+)?$/.test(l)) return setErr(t('The name must look like 1.2.3'))
    if (l === v.version) return onClose()
    onSubmit(l)
  }
  return (
    <Dialog open={open} onClose={onClose} title={t('Rename version {v}', { v: v.version })} icon={Pencil}
      actions={<><Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button><Button loading={busy} onClick={go}>{t('Save')}</Button></>}>
      <div className="stack-sm">
        <p className="muted">{t('Releases are ordered by number, so a new name can change which is newer.')}</p>
        <Field label={t('Name')} required error={err}>
          <TextInput data-initial="" ltr value={label} onChange={(e) => { setLabel(e.target.value); setErr(null) }} />
        </Field>
      </div>
    </Dialog>
  )
}
