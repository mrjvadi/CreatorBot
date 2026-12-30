import { AlertTriangle, ClipboardCheck, EyeOff, Film, RefreshCw } from 'lucide-react'
import type { Stats } from '../../../archiveApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Button, Card, CardHeader, Stat } from '../../../ui'
import { Progress } from '../../../chart'
import { STATE_ORDER, stateLabel } from './model'

export function ArchiveStatus({ stats, onReload }: { stats: Stats; onReload: () => void }) {
  const { t } = useT()
  const by = stats.by_state
  const total = Object.values(by).reduce((a, b) => a + (b ?? 0), 0)
  const trouble = (by.failed ?? 0) + (by.uncertain ?? 0)
  const rows = STATE_ORDER.filter((s) => (by[s] ?? 0) > 0)
  return (
    <div className="ar-status">
      <div className="ar-kpis">
        <Stat icon={Film} tone="teal" label={t('In the catalog')} value={n(stats.published)} />
        <Stat icon={ClipboardCheck} tone="amber" label={t('Needs review')} value={n(by.review ?? 0)} to={'/admin/archive?tab=review'} />
        <Stat icon={AlertTriangle} tone={trouble ? 'danger' : 'plain'} label={t('Failed or uncertain')} value={n(trouble)} to={'/admin/archive?tab=queue'} />
        <Stat icon={EyeOff} tone="plain" label={t('Withdrawn')} value={n(stats.withdrawn)} />
      </div>
      <Card>
        <CardHeader title={t('Posts by state')} lead={t('{n} posts seen in total', { n: n(total) })} action={<Button variant="ghost" size="sm" icon={RefreshCw} onClick={onReload}>{t('Refresh')}</Button>} />
        {rows.length === 0 ? (
          <p className="muted">{t('No post has been read yet.')}</p>
        ) : (
          <ul className="ar-bars">
            {rows.map((s) => (
              <li key={s}>
                <Progress value={by[s] ?? 0} max={total} tone={s === 'published' ? 'ok' : s === 'failed' || s === 'uncertain' ? 'danger' : s === 'review' ? 'warn' : 'accent'} label={stateLabel(s, t)} valueText={n(by[s] ?? 0)} ariaLabel={stateLabel(s, t)} />
              </li>
            ))}
          </ul>
        )}
      </Card>
    </div>
  )
}
