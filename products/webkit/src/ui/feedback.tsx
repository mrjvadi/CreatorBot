// Status blocks, composed from the shadcn/ui Alert, Card, Badge, Skeleton
// and Button primitives: notice banner, loading skeleton, empty state,
// instant-save tag. The public API is unchanged for every product panel.

import type { ReactNode } from 'react'
import { AlertTriangle, CheckCircle2, Inbox, Info, XCircle, Zap, type LucideIcon } from 'lucide-react'
import { useT } from '../i18n'
import { Alert, AlertDescription } from '../components/ui/alert'
import { Badge } from '../components/ui/badge'
import { Button } from '../components/ui/button'
import { Card } from '../components/ui/card'

/** Marks a card or section whose changes apply at once, without the save bar. */
export function InstantTag() {
  const { t } = useT()
  return (
    <Badge variant="secondary" className="pill instant nil:rounded-full" title={t('Changes here are saved as soon as you make them.')}>
      <Zap /> {t('Applies at once')}
    </Badge>
  )
}

export function Notice({ kind, children, retry }: { kind: 'error' | 'ok' | 'warn' | 'info'; children: ReactNode; retry?: () => void }) {
  const { t } = useT()
  const Icon = kind === 'error' ? XCircle : kind === 'warn' ? AlertTriangle : kind === 'info' ? Info : CheckCircle2
  return (
    <Alert variant={kind === 'error' ? 'destructive' : 'default'} className={`notice notice-${kind}`}>
      <Icon aria-hidden />
      <AlertDescription>{children}</AlertDescription>
      {retry && (
        <Button type="button" variant="ghost" size="sm" className="nil:col-start-2 nil:justify-self-start" onClick={retry}>
          {t('Try again')}
        </Button>
      )}
    </Alert>
  )
}

/** Loading state in the same card grid the loaded items will land in. */
export function Skeleton({ rows = 4 }: { rows?: number }) {
  return (
    <div className="card-grid" aria-hidden>
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="ui-card skeleton-card">
          <div className="skeleton" style={{ width: '42%', height: 20 }} />
          <div className="skeleton" style={{ width: `${90 - (i % 3) * 18}%` }} />
          <div className="skeleton" style={{ width: `${64 - (i % 3) * 12}%` }} />
        </div>
      ))}
    </div>
  )
}

export function Empty({ title, children, icon: Icon = Inbox }: { title: string; children?: ReactNode; icon?: LucideIcon }) {
  return (
    <Card className="card empty">
      <span className="empty-ico" aria-hidden>
        <Icon />
      </span>
      <strong>{title}</strong>
      {children}
    </Card>
  )
}
