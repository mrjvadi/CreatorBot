import { ChevronLeft, ChevronRight, History } from 'lucide-react'
import { monitorApi, type Action } from '../../../monitorApi'
import { useT } from '../../../i18n'
import { Button, DataTable, DateText, EmptyState, ErrorState, LinkButton, Skeleton, StatusChip, type Column } from '../../../ui'
import { useHashQuery, useLive, usePageSize } from '../shared'
import { BotName, Ltr, MonitorPage } from './common'
import { verb } from './words'

export function MonitorHistoryPage() {
  const { t } = useT()
  const [qs, setQs] = useHashQuery()
  const page = Math.max(1, Number(qs.get('page')) || 1)
  const limit = usePageSize()
  const list = useLive(() => monitorApi.actions({ limit, offset: (page - 1) * limit }), [page, limit])
  const columns: Column<Action>[] = [
    { key: 'action', primary: true, header: t('Done in the group'), cell: (x) => t(verb(x.action)) },
    { key: 'result', status: true, header: t('Result'), cell: (x) => <StatusChip tone={x.result === 'ok' ? 'ok' : 'danger'}>{x.result === 'ok' ? t('Done') : t('Not done')}</StatusChip> },
    { key: 'who', header: t('Who'), cell: (x) => <Ltr>{x.user ? '@' + x.user : String(x.user_id)}</Ltr> },
    { key: 'target', header: t('Acted on'), cell: (x) => {
      const target = x.target?.replace(new RegExp(`:${x.user_id}$`), '')
      if (!target) return '—'
      if (target.startsWith('inst:')) return <BotName id={target} names={list.data?.names} />
      return <code className="mon-ltr" dir="ltr">{target}</code>
    } },
    { key: 'at', header: t('Time'), nowrap: true, cell: (x) => <DateText iso={x.at} style="datetime" /> },
  ]
  return (
    <MonitorPage tab="history">
      <div className="mon-line mon-lead">
        <p className="mon-note">{t('Commands and buttons used in the monitoring group. Never deleted.')}</p>
        <LinkButton to="/admin/audit" variant="secondary" size="sm">{t('Panel actions')}</LinkButton>
      </div>
      {list.loading ? (
        <Skeleton.List rows={6} />
      ) : !list.data ? (
        <ErrorState error={list.error} onRetry={list.reload} />
      ) : (
        <DataTable<Action>
          caption={t('Done in the group')}
          rows={list.data.items ?? []}
          rowKey={(x) => `${x.at} ${x.user_id} ${x.action} ${x.target ?? ''}`}
          columns={columns}
          empty={<EmptyState icon={History} title={t('Nothing has been done in the group yet.')} />}
          footer={(page > 1 || list.data.more) && (
            <nav className="pager" aria-label={t('Past actions')}>
              <Button size="sm" variant="secondary" icon={ChevronRight} disabled={page === 1} onClick={() => setQs({ page: String(page - 1) })}>{t('Newer entries')}</Button>
              <Button size="sm" variant="secondary" icon={ChevronLeft} disabled={!list.data.more} onClick={() => setQs({ page: String(page + 1) })}>{t('Older entries')}</Button>
            </nav>
          )}
        />
      )}
    </MonitorPage>
  )
}
