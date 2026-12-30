// Status blocks: notice banner, loading skeleton, empty state, instant-save tag.

import type { ReactNode } from 'react'
import { AlertTriangle, CheckCircle2, Inbox, Info, XCircle, Zap, type LucideIcon } from 'lucide-react'
import { useT } from '../i18n'

/** Marks a card or section whose changes apply at once, without the save bar. */
export function InstantTag() {
  const { t } = useT()
  return (
    <span className="pill instant" title={t('Changes here are saved as soon as you make them.')}>
      <Zap /> {t('Applies at once')}
    </span>
  )
}

export function Notice({ kind, children, retry }: { kind: 'error' | 'ok' | 'warn' | 'info'; children: ReactNode; retry?: () => void }) {
  const { t } = useT()
  const Icon = kind === 'error' ? XCircle : kind === 'warn' ? AlertTriangle : kind === 'info' ? Info : CheckCircle2
  return (
    <div className={`notice notice-${kind}`} role={kind === 'error' ? 'alert' : undefined}>
      <Icon />
      <div>{children}</div>
      {retry && <button type="button" className="ghost sm" onClick={retry}>{t('Try again')}</button>}
    </div>
  )
}

export function Skeleton({ rows = 4 }: { rows?: number }) {
  return (
    <div className="card pad-0">
      <div className="skeleton-block">
        {Array.from({ length: rows }, (_, i) => (
          <div key={i} className="skeleton" style={{ width: `${90 - (i % 3) * 18}%` }} />
        ))}
      </div>
    </div>
  )
}

export function Empty({ title, children, icon: Icon = Inbox }: { title: string; children?: ReactNode; icon?: LucideIcon }) {
  return (
    <div className="card empty">
      <span className="empty-ico" aria-hidden>
        <Icon />
      </span>
      <strong>{title}</strong>
      {children}
    </div>
  )
}
