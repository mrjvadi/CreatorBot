import { useState } from 'react'
import { Bug, RotateCw, Stethoscope } from 'lucide-react'
import { monitorApi, type CheckReply, type ErrorGroup } from '../../../monitorApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Button, Card, CardHeader, Confirm, DataTable, DateText, EmptyState, ErrorState, PageHeader, Skeleton, StatusChip, useToast } from '../../../ui'
import { useFail, useLive } from '../shared'
import { ErrorDialog, useErrorColumns } from './Errors'
import { botTitle, BotWho, Ltr, MONITOR, StateChip } from './common'
import { CODES, reason, RESULTS, STEPS } from './words'

export function MonitorBotPage({ id }: { id: string }) {
  const { t } = useT()
  const live = useLive(() => monitorApi.bot(id), [id], 30_000)
  const columns = useErrorColumns()
  const [open, setOpen] = useState(0)
  const names = live.data?.names
  const header = <PageHeader title={<Ltr>{botTitle(names, id)}</Ltr>} lead={names?.[id] && <BotWho id={id} names={names} />} back={{ to: MONITOR, label: t('Monitoring') }} />
  if (live.loading) return <>{header}<Skeleton.List rows={5} /></>
  if (!live.data) return <>{header}<ErrorState error={live.error} onRetry={live.reload} /><Tools id={id} /></>
  const { component: c, users } = live.data
  return (
    <>
      {header}
      <div className="mon-grid">
        <Card as="section">
          <CardHeader title={t('Now')} />
          <dl className="mon-facts">
            <div><dt>{t('State')}</dt><dd><StateChip state={c.state} /></dd></div>
            {c.reason && <div><dt>{t('Reason')}</dt><dd>{reason(t, c.reason)}<span className="mon-sub"><Ltr>{c.reason}</Ltr></span></dd></div>}
            <div><dt>{t('Product')}</dt><dd>{c.product ? <Ltr>{`${c.product} ${c.version ?? ''}`}</Ltr> : t('Unknown')}</dd></div>
            <div><dt>{t('Server')}</dt><dd>{c.server ? <Ltr>{c.server}</Ltr> : t('Unknown')}</dd></div>
            <div><dt>{t('Users')}</dt><dd>{users === undefined ? t('Unknown') : n(users)}</dd></div>
            <div><dt>{t('Since when')}</dt><dd><DateText iso={c.since} style="datetime" /></dd></div>
            <div><dt>{t('Last report')}</dt><dd><DateText iso={c.seen_at} /></dd></div>
          </dl>
        </Card>
        <Tools id={id} onRestarted={live.reload} />
      </div>
      <section className="mon-bots" aria-label={t('Errors')}>
        <h2 className="mon-h">{t('Errors of this bot')}</h2>
        <DataTable<ErrorGroup>
          caption={t('Errors of this bot')}
          rows={live.data.errors ?? []}
          rowKey={(e) => String(e.id)}
          columns={columns.filter((x) => x.key !== 'bots' && x.key !== 'source')}
          actions={(e) => <Button size="sm" variant="secondary" onClick={() => setOpen(e.id)}>{t('Details')}</Button>}
          empty={<EmptyState icon={Bug} title={t('No open error.')} />}
        />
      </section>
      {open > 0 && <ErrorDialog id={open} onClose={() => setOpen(0)} onChange={live.reload} />}
    </>
  )
}

function Tools({ id, onRestarted }: { id: string; onRestarted?: () => void }) {
  const { t } = useT()
  const fail = useFail()
  const toast = useToast()
  const [result, setResult] = useState<CheckReply | null>(null)
  const [checking, setChecking] = useState(false)
  const [ask, setAsk] = useState(false)
  const [restarting, setRestarting] = useState(false)
  const check = async () => {
    setChecking(true)
    try {
      setResult(await monitorApi.check(id))
    } catch (e) {
      fail(e)
    }
    setChecking(false)
  }
  const restart = async () => {
    setRestarting(true)
    try {
      await monitorApi.restart(id)
      toast('ok', t('Restart accepted'))
      setResult(null)
      onRestarted?.()
    } catch (e) {
      fail(e)
    }
    setRestarting(false)
    setAsk(false)
  }
  return (
    <Card as="section">
      <CardHeader title={t('Test and restart')} />
      <div className="mon-tools">
        <Button icon={Stethoscope} loading={checking} onClick={check}>{t('Test now')}</Button>
        <Button icon={RotateCw} variant="secondary" onClick={() => setAsk(true)}>{t('Restart')}</Button>
      </div>
      <div aria-live="polite">
        {result && (
          <ul className="mon-list">
            {(result.steps ?? []).map((s) => {
              // Polling is a way of working, not an unknown.
              const [label, tone] = s.code === 'polling' ? ['Normal', 'info' as const] : RESULTS[s.result] ?? [s.result, 'neutral' as const]
              return (
                <li key={s.step} className="mon-line">
                  <span>{t(STEPS[s.step] ?? s.step)}{s.code && CODES[s.code] && <span className="mon-sub">{t(CODES[s.code]!)}</span>}</span>
                  <StatusChip tone={tone}>{t(label)}</StatusChip>
                </li>
              )
            })}
          </ul>
        )}
        {!result && <p className="mon-note">{t('The test sends nothing to the bot’s users.')}</p>}
      </div>
      <Confirm
        open={ask}
        danger={false}
        title={t('Restart this bot?')}
        consequence={t('It stops answering for a few seconds. Data, token and version stay. The restart is recorded.')}
        confirmLabel={t('Restart')}
        busy={restarting}
        onConfirm={restart}
        onClose={() => setAsk(false)}
      />
    </Card>
  )
}
