import { useState, useSyncExternalStore, type FormEvent } from 'react'
import { ChevronDown, KeyRound, Plus, ShieldAlert, Trash2 } from 'lucide-react'
import { apiTokens, type ApiTokenInfo } from '../api'
import { useT } from '../i18n'
import { describe, n, useLoad, useMedia } from '../lib'
import { Button, Card, Confirm, CopyField, DateText, Dialog, ErrorState, Field, IconButton, Notice, Skeleton, TextInput, useToast } from '../ui'

// The token just created lives only here, in memory. It is never written to
// localStorage, the URL or the console, and a reload forgets it.
let fresh: { id: string; name: string; value: string } | null = null
const subs = new Set<() => void>()
const setFresh = (v: typeof fresh) => {
  fresh = v
  subs.forEach((f) => f())
}
export function useFreshToken() {
  return useSyncExternalStore(
    (cb) => {
      subs.add(cb)
      return () => void subs.delete(cb)
    },
    () => fresh,
  )
}

export function TokenCard({ enabled, perDay }: { enabled: boolean; perDay?: number }) {
  const { t } = useT()
  const toast = useToast()
  const [list, reload] = useLoad(() => apiTokens.list(), [])
  const [creating, setCreating] = useState(false)
  const [revoke, setRevoke] = useState<ApiTokenInfo | null>(null)
  const [busy, setBusy] = useState(false)
  const items = list.state === 'ok' ? list.data.tokens : []
  const phone = useMedia('(max-width: 959px)')
  const [open, setOpen] = useState(false)
  const showBody = !phone || open

  async function doRevoke() {
    if (!revoke) return
    setBusy(true)
    try {
      await apiTokens.revoke(revoke.id)
      if (fresh?.id === revoke.id) setFresh(null)
      setRevoke(null)
      toast('ok', t('Token revoked'))
      reload()
    } catch (e) {
      toast('error', describe(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card as="section" className="tk">
      <div className="tk-head">
        {phone ? (
          <button type="button" className="tk-toggle" aria-expanded={open} onClick={() => setOpen(!open)}>
            <KeyRound size={16} aria-hidden />
            <span><bdi dir="rtl">{t('API token')}</bdi>{enabled && list.state === 'ok' && <> · <bdi dir="rtl">{t('{n} active tokens', { n: n(items.length) })}</bdi></>}</span>
            <ChevronDown className="tk-chev" aria-hidden />
          </button>
        ) : (
          <div>
            <h2 className="tk-title"><KeyRound size={16} aria-hidden />{t('API token')}</h2>
            <p className="lead">{t('One token opens every service below. Keep it secret.')}</p>
          </div>
        )}
        {enabled && <Button size="sm" icon={Plus} onClick={() => setCreating(true)}>{t('Create token')}</Button>}
      </div>
      {!enabled && <Notice tone="warn">{t('API tokens are not available on this platform yet.')}</Notice>}
      {enabled && showBody && list.state === 'loading' && <Skeleton.List rows={2} />}
      {enabled && showBody && list.state === 'error' && <ErrorState error={list.error} onRetry={reload} />}
      {enabled && showBody && list.state === 'ok' && (items.length === 0 ? (
        <div className="tk-empty">
          <p>{t('You have no token yet. Create one to call the services from your own code.')}</p>
        </div>
      ) : (
        <ul className="tk-list">
          {items.map((k) => (
            <li key={k.id} className="tk-row">
              <div className="tk-main">
                <strong dir="auto">{k.name}</strong>
                <span className="tk-prefix"><bdi dir="ltr" className="mono">{k.prefix}••••••••</bdi></span>
              </div>
              <dl className="tk-meta">
                <div><dt>{t('Created')}</dt><dd><DateText iso={k.created_at} style="date" /></dd></div>
                <div><dt>{t('Last use')}</dt><dd>{k.last_used_at ? <DateText iso={k.last_used_at} /> : t('Never')}</dd></div>
                <div><dt>{t('Today')}</dt><dd>{n(k.requests_today ?? 0)}{perDay ? <span className="muted"> / {n(perDay)}</span> : null}</dd></div>
                <div><dt>{t('Total requests')}</dt><dd>{n(k.total_requests ?? 0)}</dd></div>
              </dl>
              <IconButton icon={Trash2} variant="ghost" label={t('Revoke token {name}', { name: k.name })} onClick={() => setRevoke(k)} />
            </li>
          ))}
        </ul>
      ))}
      <CreateDialog open={creating} onClose={() => setCreating(false)} onDone={reload} />
      <Confirm
        open={!!revoke}
        title={t('Revoke this token?')}
        consequence={t('Code that uses it stops working right away. This cannot be undone.')}
        body={revoke && <p className="tk-confirm-name"><strong dir="auto">{revoke.name}</strong> <bdi dir="ltr" className="mono muted">{revoke.prefix}••••</bdi></p>}
        confirmLabel={t('Revoke token')}
        busy={busy}
        onConfirm={() => void doRevoke()}
        onClose={() => setRevoke(null)}
      />
    </Card>
  )
}

function CreateDialog({ open, onClose, onDone }: { open: boolean; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [made, setMade] = useState<string | null>(null)

  function close() {
    setMade(null)
    setName('')
    setError('')
    onClose()
  }
  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!name.trim()) {
      setError(t('Give the token a name so you can recognise it.'))
      return
    }
    setBusy(true)
    setError('')
    try {
      const r = await apiTokens.create(name.trim())
      setFresh({ id: r.id, name: r.name, value: r.token })
      setMade(r.token)
      onDone()
    } catch (e2) {
      setError(describe(e2))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog
      open={open}
      onClose={close}
      title={made ? t('Your token is ready') : t('Create an API token')}
      icon={KeyRound}
      actions={made
        ? <Button data-initial="" onClick={close}>{t('I saved it')}</Button>
        : <>
            <Button variant="secondary" onClick={close}>{t('Cancel')}</Button>
            <Button type="submit" form="tk-create" loading={busy}>{t('Create token')}</Button>
          </>}
    >
      {made ? (
        <div className="tk-reveal">
          <CopyField label={t('Token')} value={made} />
          <p className="tk-once"><ShieldAlert size={16} aria-hidden />{t('This is the only time the full token is shown. Copy it now; later only its first letters are visible.')}</p>
          <p className="muted small">{t('While this page stays open, the examples below use this token automatically.')}</p>
        </div>
      ) : (
        <form id="tk-create" onSubmit={(e) => void submit(e)}>
          <Field label={t('Token name')} hint={t('For example: my website, my bot')} error={error || null}>
            <TextInput data-initial="" value={name} maxLength={60} onChange={(e) => setName(e.target.value)} autoComplete="off" />
          </Field>
        </form>
      )}
    </Dialog>
  )
}
