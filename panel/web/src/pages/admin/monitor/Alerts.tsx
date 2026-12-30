import { useState } from 'react'
import { BellOff, Check } from 'lucide-react'
import { monitorApi, type Alert, type Names } from '../../../monitorApi'
import { useT } from '../../../i18n'
import { Link, n } from '../../../lib'
import { Button, DateText, EmptyState, ErrorState, Pagination, Select, Skeleton, StatusChip, useToast } from '../../../ui'
import { useFail, useHashQuery, useLive, usePageSize } from '../shared'
import { botPath, botTitle, BotWho, Ltr, MonitorPage } from './common'
import { ALERTS, reason } from './words'

export function MonitorAlertsPage() {
  const { t } = useT()
  const [qs, setQs] = useHashQuery()
  const show = qs.get('show') ?? 'open'
  const page = Math.max(1, Number(qs.get('page')) || 1)
  const limit = usePageSize()
  const list = useLive(() => monitorApi.alerts({ open: show === 'open' ? '1' : '', limit, offset: (page - 1) * limit }), [show, page, limit], 30_000)
  return (
    <MonitorPage tab="alerts">
      <div className="mon-filters">
        <Select aria-label={t('State')} value={show} onChange={(e) => setQs({ show: e.target.value, page: null })}>
          <option value="open">{t('Open alerts')}</option>
          <option value="all">{t('All alerts, with history')}</option>
        </Select>
      </div>
      {list.loading ? (
        <Skeleton.List rows={5} />
      ) : !list.data ? (
        <ErrorState error={list.error} onRetry={list.reload} />
      ) : !list.data.items?.length ? (
        <EmptyState icon={Check} title={show === 'open' ? t('Nothing is wrong right now.') : t('No alert has been raised yet.')} />
      ) : (
        <>
          <ul className="mon-alerts">
            {list.data.items.map((a) => <AlertRow key={a.id} a={a} names={list.data!.names} onChange={list.reload} />)}
          </ul>
          {list.data.total > limit && <Pagination page={page} pageSize={limit} total={list.data.total} onPage={(p) => setQs({ page: String(p) })} />}
        </>
      )}
    </MonitorPage>
  )
}

function AlertRow({ a, names, onChange }: { a: Alert; names?: Names; onChange: () => void }) {
  const { t } = useT()
  const fail = useFail()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  const muted = !!a.muted_until && new Date(a.muted_until).getTime() > Date.now()
  const run = async (p: Promise<unknown>, done: string) => {
    setBusy(true)
    try {
      await p
      toast('ok', done)
      onChange()
    } catch (e) {
      fail(e)
    }
    setBusy(false)
  }
  const bot = (a.kind === 'failed' || a.kind === 'restart') && a.args.name?.startsWith('inst:') ? a.args.name : ''
  const sentence = t(ALERTS[a.kind] ?? a.kind, bot ? { ...a.args, name: '\u2066' + botTitle(names, bot) + '\u2069' } : a.args)
  return (
    <li className={'mon-alert' + (a.resolved_at ? ' is-over' : '')}>
      <div className="mon-line">
        <b className="mon-what" dir="auto">{bot ? <Link to={botPath(bot)}>{sentence}</Link> : sentence}</b>
        <StatusChip tone={a.resolved_at ? 'ok' : a.severity === 'urgent' ? 'danger' : 'warn'}>
          {a.resolved_at ? t('Over') : a.severity === 'urgent' ? t('Urgent') : t('Important')}
        </StatusChip>
      </div>
      {bot && <BotWho id={bot} names={names} />}
      {a.kind === 'failed' && a.args.reason && <p className="mon-sub">{reason(t, a.args.reason)} (<Ltr>{a.args.reason}</Ltr>)</p>}
      <p className="mon-sub">
        {t('Since')} <DateText iso={a.opened_at} style="datetime" />
        {a.resolved_at && <> · {t('Over at')} <DateText iso={a.resolved_at} style="datetime" /></>}
        {a.acked_by && <> · {t('Seen by')} <Ltr>{a.acked_by.replace(/^user:/, '')}</Ltr></>}
        {muted && <> · {t('Muted until')} <DateText iso={a.muted_until} style="datetime" /></>}
      </p>
      {!a.resolved_at && (
        <div className="mon-actions">
          {!a.acked_by && <Button size="sm" variant="secondary" icon={Check} loading={busy} onClick={() => run(monitorApi.ack(a.id), t('Marked as seen'))}>{t('Seen')}</Button>}
          {muted ? (
            <Button size="sm" variant="ghost" loading={busy} onClick={() => run(monitorApi.mute(a.id, 0), t('Messages are on again'))}>{t('Unmute')}</Button>
          ) : (
            <span className="mon-mute">
              <BellOff aria-hidden />
              <Select aria-label={t('Mute')} value="" disabled={busy} onChange={(e) => e.target.value && run(monitorApi.mute(a.id, Number(e.target.value)), t('Muted'))}>
                <option value="">{t('Mute')}</option>
                {[1, 8, 24].map((h) => <option key={h} value={h}>{t('For {hours} hours', { hours: n(h) })}</option>)}
              </Select>
            </span>
          )}
        </div>
      )}
    </li>
  )
}
