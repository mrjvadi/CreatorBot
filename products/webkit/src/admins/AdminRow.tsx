import { useState } from 'react'
import { Save, Trash2, UserRound } from 'lucide-react'
import { useT } from '../i18n'
import { describe } from '../lib/load'
import { Confirm, Notice, Switch, useToast } from '../ui'
import type { AdminRecord, AdminsProps, PermDef } from './types'

type Props<P> = AdminsProps<P> & {
  admin: AdminRecord<P>
  grantable: (k: keyof P & string) => boolean
  onChange: (a: AdminRecord<P>) => void
  onRemoved: (id: number) => void
}

/** One admin: a switch per permission, saved at once or with «Save», and the server's refusal in words. */
export function AdminRow<P extends Record<string, boolean | undefined>>({ admin: a, me, source, perms, flags = [], mode = 'instant', ids, grantable, onChange, onRemoved }: Props<P>) {
  const { t } = useT()
  const toast = useToast()
  const [draft, setDraft] = useState<P>(a.perms)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [removing, setRemoving] = useState(false)
  const self = a.telegram_id === me.telegram_id
  const drafting = mode === 'draft'
  const shown = drafting && !a.owner ? draft : a.perms
  const dirty = perms.some((p) => !!draft[p.key] !== !!a.perms[p.key])

  async function run(op: () => Promise<void>, done: string) {
    setBusy(true)
    setError('')
    try {
      await op()
      if (drafting) toast('ok', t(done))
    } catch (e) {
      if (drafting) toast('error', t(describe(e)))
      else setError(describe(e))
    } finally {
      setBusy(false)
    }
  }

  const save = (change: Partial<P>) => run(async () => {
    const saved = await source.save(a.telegram_id, change)
    setDraft(saved.perms)
    onChange(saved)
  }, 'Saved')

  const toggle = (p: PermDef<P>, locked: boolean) => (
    <Switch
      key={p.key}
      label={t(p.label)}
      hint={t(p.hint)}
      checked={!!shown[p.key]}
      disabled={a.owner || busy || locked}
      onChange={(v) => (drafting ? setDraft((s) => ({ ...s, [p.key]: v })) : void save({ [p.key]: v } as Partial<P>))}
    />
  )

  return (
    <section className="card admin-block">
      <header className="admin-head">
        <span className="row-ico" aria-hidden>
          <UserRound />
        </span>
        <div className="grow">
          <code dir="ltr">{ids ? ids.show(String(a.telegram_id)) : a.telegram_id}</code>
          <div className="meta">
            {a.owner && <span className="badge">{t('Owner')}</span>}
            {self && <span className="badge">{t('You')}</span>}
          </div>
        </div>
        {!a.owner && drafting && (
          <button type="button" className="secondary" disabled={!dirty || busy} onClick={() => void save(draft)}>
            <Save /> {t('Save')}
          </button>
        )}
        {!a.owner && !self && (
          <button type="button" className="danger icon" disabled={busy} title={t('Remove')} aria-label={t('Remove')} onClick={() => setRemoving(true)}>
            <Trash2 />
          </button>
        )}
      </header>
      {!a.owner && flags.map((p) => toggle(p, self))}
      <div className="perm-grid">{perms.map((p) => toggle(p, !grantable(p.key)))}</div>
      {error && <Notice kind="error">{t(error)}</Notice>}
      <Confirm
        open={removing}
        title={t('Remove admin {id}', { id: a.telegram_id })}
        body={t('Their access to the panel is removed.')}
        confirmLabel={t('Remove')}
        onClose={() => setRemoving(false)}
        onConfirm={() => {
          setRemoving(false)
          void run(async () => {
            await source.remove(a.telegram_id)
            onRemoved(a.telegram_id)
          }, 'Removed')
        }}
      />
    </section>
  )
}
