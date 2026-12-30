import { useState, type FormEvent } from 'react'
import { Plus, ShieldCheck, UserRound } from 'lucide-react'
import { PERMISSIONS } from '../../../access'
import { accessApi, type AccessList, type PanelAdmin } from '../../../accessApi'
import { useMe } from '../../../App'
import { useT } from '../../../i18n'
import { Badge, Button, Card, CardHeader, DataTable, DateText, Dialog, EmptyState, ErrorState, Field, PageHeader, Skeleton, TextInput, useErrorText, useToast, type Column } from '../../../ui'
import { useLive } from '../shared'
import '../../../styles/pages/admin.css'
import '../../../styles/pages/access.css'

const idOf = (user: string) => user.replace(/^user:/, '')

export function AccessPage() {
  const { t } = useT()
  const list = useLive(accessApi.list, [])
  const [editing, setEditing] = useState<PanelAdmin | 'new' | null>(null)
  const [removing, setRemoving] = useState<PanelAdmin | null>(null)

  return (
    <>
      <PageHeader title={t('Panel admins')} lead={t('A new admin has no access until you tick it.')} action={<Button icon={Plus} onClick={() => setEditing('new')}>{t('Add an admin')}</Button>} />
      {list.loading ? (
        <Skeleton.List rows={4} />
      ) : !list.data ? (
        <ErrorState error={list.error} onRetry={list.reload} />
      ) : (
        <div className="stack">
          <Admins data={list.data} onEdit={setEditing} onRemove={setRemoving} />
          <Card>
            <CardHeader title={t('Owners')} lead={t('Set in the server configuration. They hold every permission and cannot be changed here.')} />
            <ul className="acc-owners">
              {list.data.owners.map((o) => (
                <li key={o}><ShieldCheck aria-hidden size={16} /><bdi className="mono">{idOf(o)}</bdi></li>
              ))}
            </ul>
          </Card>
        </div>
      )}
      {editing && list.data && <EditDialog admin={editing === 'new' ? null : editing} grantable={list.data.grantable} all={list.data.all} onClose={() => setEditing(null)} onSaved={() => { setEditing(null); list.reload() }} />}
      {removing && <RemoveDialog admin={removing} onClose={() => setRemoving(null)} onDone={() => { setRemoving(null); list.reload() }} />}
    </>
  )
}

function Admins({ data, onEdit, onRemove }: { data: AccessList; onEdit: (a: PanelAdmin) => void; onRemove: (a: PanelAdmin) => void }) {
  const { t } = useT()
  const me = useMe()
  const columns: Column<PanelAdmin>[] = [
    { key: 'id', primary: true, header: t('Telegram ID'), cell: (a) => <span className="acc-id"><UserRound aria-hidden size={16} /><bdi className="mono">{idOf(a.user)}</bdi></span> },
    { key: 'perms', header: t('Permissions'), cell: (a) => (
      <span className="acc-badges">
        {a.permissions.length === 0 ? <span className="muted">{t('No access yet')}</span> : a.permissions.map((p) => <Badge key={p} tone="neutral">{t(PERMISSIONS[p]?.label ?? p)}</Badge>)}
      </span>
    ) },
    { key: 'added', header: t('Time'), nowrap: true, hideOnCard: true, cell: (a) => <DateText iso={a.added_at} /> },
  ]
  return (
    <div className="admin-list">
      <DataTable<PanelAdmin>
        caption={t('Added admins')}
        rows={data.admins}
        rowKey={(a) => a.user}
        columns={columns}
        actions={(a) => idOf(a.user) === String(me.telegram_id) ? null : (
          <span className="acc-actions">
            <Button size="sm" variant="secondary" onClick={() => onEdit(a)}>{t('Change access')}</Button>
            <Button size="sm" variant="ghost" onClick={() => onRemove(a)}>{t('Remove admin')}</Button>
          </span>
        )}
        empty={<EmptyState icon={UserRound} title={t('No admin has been added.')} />}
      />
    </div>
  )
}

function EditDialog({ admin, grantable, all, onClose, onSaved }: { admin: PanelAdmin | null; grantable: string[]; all: string[]; onClose: () => void; onSaved: () => void }) {
  const { t } = useT()
  const errorText = useErrorText()
  const toast = useToast()
  const [id, setId] = useState(admin ? idOf(admin.user) : '')
  const [picked, setPicked] = useState<string[]>(admin?.permissions ?? [])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const valid = /^[1-9][0-9]{0,15}$/.test(id.trim())

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!valid || busy) return
    setBusy(true)
    setError('')
    try {
      await accessApi.save(id.trim(), picked)
      toast('ok', t('Saved'))
      onSaved()
    } catch (err) {
      setError(errorText(err instanceof Error ? err.message : String(err)))
      setBusy(false)
    }
  }

  return (
    <Dialog open onClose={onClose} title={admin ? t('Change access') : t('Add an admin')} actions={<>
      <Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button>
      <Button type="submit" form="acc-edit" loading={busy} disabled={!valid}>{t('Save')}</Button>
    </>}>
      <form id="acc-edit" className="stack" onSubmit={submit}>
        {!admin && (
          <Field label={t('Telegram ID')} required>
            <TextInput ltr inputMode="numeric" value={id} onChange={(e) => setId(e.target.value)} />
          </Field>
        )}
        <fieldset className="acc-perms">
          <legend>{t('Permissions')}</legend>
          {all.map((p) => {
            const locked = !grantable.includes(p)
            return (
              <label key={p} className={locked ? 'is-locked' : undefined}>
                <input type="checkbox" checked={picked.includes(p)} disabled={locked} onChange={(e) => setPicked(e.target.checked ? [...picked, p] : picked.filter((x) => x !== p))} />
                <span><strong>{t(PERMISSIONS[p]?.label ?? p)}</strong><span className="muted small">{t(PERMISSIONS[p]?.what ?? '')}</span></span>
              </label>
            )
          })}
        </fieldset>
        {grantable.length < all.length && <p className="muted small">{t('You cannot change a permission you do not hold.')}</p>}
        <p className="muted small">{t('Money decisions and refunds cannot be granted here.')}</p>
        {error && <p className="acc-error" role="alert">{error}</p>}
      </form>
    </Dialog>
  )
}

function RemoveDialog({ admin, onClose, onDone }: { admin: PanelAdmin; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const errorText = useErrorText()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function remove() {
    setBusy(true)
    try {
      await accessApi.remove(idOf(admin.user))
      onDone()
    } catch (err) {
      setError(errorText(err instanceof Error ? err.message : String(err)))
      setBusy(false)
    }
  }
  return (
    <Dialog open danger onClose={onClose} title={t('Remove admin {id}?', { id: idOf(admin.user) })} actions={<>
      <Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button>
      <Button variant="danger" loading={busy} onClick={remove}>{t('Remove admin')}</Button>
    </>}>
      <p>{t('They lose all access at once. The history stays.')}</p>
      {error && <p className="acc-error" role="alert">{error}</p>}
    </Dialog>
  )
}
