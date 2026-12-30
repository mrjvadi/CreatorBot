import { useState } from 'react'
import { Bug } from 'lucide-react'
import { monitorApi, type ErrorGroup } from '../../../monitorApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Button, DataTable, DateText, Dialog, EmptyState, ErrorState, Pagination, Select, Skeleton, StatusChip, useToast, type Column } from '../../../ui'
import { useFail, useHashQuery, useLive, usePageSize } from '../shared'
import { BotName, botTitle, Ltr, MonitorPage } from './common'

export function MonitorErrorsPage() {
  const { t } = useT()
  const [qs, setQs] = useHashQuery()
  const status = qs.get('status') ?? 'open'
  const page = Math.max(1, Number(qs.get('page')) || 1)
  const limit = usePageSize()
  const list = useLive(() => monitorApi.errors({ status, limit, offset: (page - 1) * limit }), [status, page, limit])
  const open = Number(qs.get('error')) || 0
  const columns = useErrorColumns()
  return (
    <MonitorPage tab="errors">
      <div className="mon-filters">
        <Select aria-label={t('State')} value={status} onChange={(e) => setQs({ status: e.target.value, page: null })}>
          <option value="open">{t('Open errors')}</option>
          <option value="resolved">{t('Resolved errors')}</option>
          <option value="all">{t('All errors')}</option>
        </Select>
      </div>
      {list.loading ? (
        <Skeleton.List rows={6} />
      ) : !list.data ? (
        <ErrorState error={list.error} onRetry={list.reload} />
      ) : (
        <DataTable<ErrorGroup>
          caption={t('Errors')}
          rows={list.data.items ?? []}
          rowKey={(e) => String(e.id)}
          columns={columns}
          actions={(e) => <Button size="sm" variant="secondary" onClick={() => setQs({ error: String(e.id) })}>{t('Details')}</Button>}
          empty={<EmptyState icon={Bug} title={t('No error here.')} />}
          footer={list.data.total > limit && <Pagination page={page} pageSize={limit} total={list.data.total} onPage={(p) => setQs({ page: String(p) })} />}
        />
      )}
      {open > 0 && <ErrorDialog id={open} onClose={() => setQs({ error: null })} onChange={list.reload} />}
    </MonitorPage>
  )
}

export function useErrorColumns(): Column<ErrorGroup>[] {
  const { t } = useT()
  return [
    { key: 'message', primary: true, header: t('Message'), cell: (e) => <span className="mon-msg"><Ltr>{e.message}</Ltr>{e.error && <span className="mon-sub"><Ltr>{e.error}</Ltr></span>}</span> },
    { key: 'source', header: t('Source'), cell: (e) => <Ltr>{e.source}</Ltr> },
    { key: 'count', header: t('Count'), align: 'end', cell: (e) => n(e.count) },
    { key: 'bots', header: t('Bots'), align: 'end', hideOnCard: true, cell: (e) => (e.bots ? n(e.bots) : '—') },
    { key: 'last', header: t('Last time'), nowrap: true, cell: (e) => <DateText iso={e.last_at} /> },
  ]
}

export function ErrorDialog({ id, onClose, onChange }: { id: number; onClose: () => void; onChange: () => void }) {
  const { t } = useT()
  const fail = useFail()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  const one = useLive(() => monitorApi.error(id), [id])
  const e = one.data
  const resolve = async () => {
    setBusy(true)
    try {
      await monitorApi.resolve(id)
      toast('ok', t('Marked as resolved'))
      onChange()
      onClose()
    } catch (x) {
      fail(x)
      setBusy(false)
    }
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('Error {id}', { id: n(id) })}
      actions={
        <>
          <Button variant="secondary" onClick={onClose}>{t('Close')}</Button>
          {e && !e.resolved_at && <Button loading={busy} onClick={resolve}>{t('Mark resolved')}</Button>}
        </>
      }
    >
      {one.loading ? <Skeleton.List rows={3} /> : !e ? <ErrorState error={one.error} onRetry={one.reload} /> : (
        <div className="mon-detail">
          <p><Ltr>{e.message}</Ltr></p>
          {e.resolved_at && <StatusChip tone="ok">{t('Resolved')}</StatusChip>}
          <dl className="mon-facts">
            <div><dt>{t('Source')}</dt><dd><Ltr>{e.source}</Ltr></dd></div>
            <div><dt>{t('Count')}</dt><dd>{n(e.count)}</dd></div>
            <div><dt>{t('First seen')}</dt><dd><DateText iso={e.first_at} style="datetime" /></dd></div>
            <div><dt>{t('Last time')}</dt><dd><DateText iso={e.last_at} style="datetime" /></dd></div>
            {(e.versions?.length ?? 0) > 0 && <div><dt>{t('Versions')}</dt><dd><Ltr>{e.versions!.join(', ')}</Ltr></dd></div>}
          </dl>
          {(e.samples ?? []).map((s, i) => {
            const bot = s.component.startsWith('bot:') ? s.component.slice(4) : ''
            return (
            <details key={i} open={i === 0}>
              <summary><Ltr>{bot ? botTitle(e.names, bot) : s.component}</Ltr> · <DateText iso={s.at} style="datetime" /></summary>
              {bot && <BotName id={bot} names={e.names} />}
              <pre dir="ltr">{[s.error, s.stack].filter(Boolean).join('\n\n') || t('No more detail was logged.')}</pre>
            </details>
            )
          })}
        </div>
      )}
    </Dialog>
  )
}
