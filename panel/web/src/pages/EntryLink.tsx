import { useState } from 'react'
import { createPortal } from 'react-dom'
import { Link2 } from 'lucide-react'
import { api } from '../api'
import { useT } from '../i18n'
import { Button, CopyField, Dialog, Notice } from '../ui'
import { describe, useLoad } from '../lib'
import type { Config } from '../api'

// «کپی لینک ورود»: a one-time link that opens THIS bot's panel on any device
// with no login. It is made on demand, valid ten minutes and for one use; the
// token sits after the # so it is never sent to a server. Hidden when the hub
// has no panel-auth store (config.entry_link).
export function EntryLinkButton({ id, className }: { id: string; className?: string }) {
  const { t } = useT()
  const [cfg] = useLoad<Config>(() => api.config(), [])
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [link, setLink] = useState('')
  const [error, setError] = useState('')
  if (cfg.state !== 'ok' || !cfg.data.entry_link) return null

  async function make() {
    setOpen(true)
    setBusy(true)
    setError('')
    setLink('')
    try {
      const r = await api.entryLink(id)
      setLink(r.url)
      // Best effort: some browsers refuse a copy that follows a network call;
      // the dialog has the link and a copy button either way.
      void navigator.clipboard?.writeText(r.url).catch(() => undefined)
    } catch (e) {
      setError(describe(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <Button variant="secondary" className={className} icon={Link2} onClick={() => void make()}>
        {t('Copy sign-in link')}
      </Button>
      {createPortal(<Dialog
        open={open}
        onClose={() => { setOpen(false); setLink('') }}
        title={t('One-time sign-in link')}
        icon={Link2}
        actions={<Button variant="secondary" onClick={() => { setOpen(false); setLink('') }}>{t('Close')}</Button>}
      >
        {error && <Notice tone="error">{error}</Notice>}
        {busy && <p className="muted">{t('Loading')}</p>}
        {link && (
          <div className="stack-sm">
            <CopyField label={t('Link')} value={link} copyLabel={t('Copy sign-in link')} />
            <p className="small muted">{t('Opens this bot’s panel on any device without signing in. Valid for 10 minutes and works once. Do not share it.')}</p>
          </div>
        )}
      </Dialog>, document.body)}
    </>
  )
}
