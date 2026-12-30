import { useState } from 'react'
import { Loader2, UserPlus } from 'lucide-react'
import { useT } from '../i18n'
import { describe } from '../lib/load'
import { Notice, useToast } from '../ui'
import type { AdminRecord, AdminsProps } from './types'

const asTyped = { show: (v: string) => v, parse: (v: string) => v.replace(/\D/g, '') }

type Props<P> = AdminsProps<P> & { grantable: (k: keyof P & string) => boolean; onAdded: (a: AdminRecord<P>) => void }

/** The «New admin» card: a Telegram number; Enter adds. */
export function AddAdmin<P extends Record<string, boolean | undefined>>({ source, perms, start, newHint, mode, ids = asTyped, grantable, onAdded }: Props<P>) {
  const { t } = useT()
  const toast = useToast()
  const [id, setId] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function add() {
    setBusy(true)
    setError('')
    try {
      const given = Object.fromEntries(perms.map((p) => [p.key, !!start[p.key] && grantable(p.key)])) as P
      onAdded(await source.add(Number(id), given))
      setId('')
      if (mode === 'draft') toast('ok', t('Added'))
    } catch (e) {
      if (mode === 'draft') toast('error', t(describe(e)))
      else setError(describe(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="card">
      <div className="card-head">
        <div>
          <h2>
            <UserPlus aria-hidden /> {t('New admin')}
          </h2>
          <p className="lead">{t(newHint)}</p>
        </div>
      </div>
      <form className="add-admin" onSubmit={(e) => { e.preventDefault(); if (id && !busy) void add() }}>
        <input className="ltr" placeholder={t('Telegram number')} aria-label={t('Telegram number')} inputMode="numeric" autoComplete="off" value={ids.show(id)} disabled={busy} onChange={(e) => setId(ids.parse(e.target.value))} />
        <button type="submit" disabled={busy || !id}>
          {busy ? <Loader2 className="spin" /> : <UserPlus />} {t('Add')}
        </button>
      </form>
      {error && <Notice kind="error">{t(error)}</Notice>}
    </section>
  )
}
