// The pieces of a settings card: loading, state pill, save bar.
import type { ReactNode } from 'react'
import { Loader2 } from 'lucide-react'
import { useT } from '../i18n'
import { Notice, Skeleton } from '../ui'

export function Loading({ state, error, retry }: { state: 'loading' | 'error' | 'ok'; error?: string; retry: () => void }) {
  const { t } = useT()
  if (state === 'loading') return <Skeleton rows={5} />
  if (state === 'error') return <Notice kind="error" retry={retry}>{t(error ?? '')}</Notice>
  return null
}

/** The state of a switched feature: offered, switched off, or on but incomplete. */
export function OfferState({ active, enabled }: { active: boolean; enabled: boolean }) {
  const { t } = useT()
  if (active) return <span className="pill ok">{t('Offered in the bot')}</span>
  return enabled ? <span className="pill warn">{t('On, but not offered yet')}</span> : <span className="pill">{t('Off')}</span>
}

export function SaveBar({ dirty, busy, onSave, onReset, error }: { dirty: boolean; busy: boolean; onSave: () => void; onReset: () => void; error: string }) {
  const { t } = useT()
  return (
    <>
      {error && <Notice kind="error">{t(error)}</Notice>}
      {dirty && (
        <div className="savebar" role="region" aria-label={t('Unsaved changes')}>
          <span className="savebar-msg"><span className="dot" /> {t('Unsaved changes')}</span>
          <div className="savebar-actions">
            <button type="button" className="secondary" disabled={busy} onClick={onReset}>{t('Discard')}</button>
            <button type="button" disabled={busy} onClick={onSave}>{busy && <Loader2 className="spin" />} {t('Save')}</button>
          </div>
        </div>
      )}
    </>
  )
}

export function Card({ title, lead, aside, children }: { title: string; lead?: string; aside?: ReactNode; children: ReactNode }) {
  return (
    <section className="card">
      <div className="card-head">
        <div><h2>{title}</h2>{lead && <p className="lead">{lead}</p>}</div>
        {aside}
      </div>
      {children}
    </section>
  )
}

