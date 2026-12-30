import { useState } from 'react'
import { agentApi, type AgentStatus, type Check } from '../../../agentApi'
import { Bars } from '../../../chart'
import { currentLocale, useT } from '../../../i18n'
import { n, when } from '../../../lib'
import { Button, Card, CardHeader, Confirm, ErrorState, Notice, Skeleton, Stat, StatusChip, Switch, useErrorText } from '../../../ui'
import { useFail, useLive } from '../shared'
import { ModelState } from './ModelState'
import { TryIt } from './TryIt'
import { useDuration } from './useDuration'
import type { SettingsState } from './useSettings'

export function OverviewTab({ settings }: { settings: SettingsState }) {
  const live = useLive(agentApi.status, [], 30_000)
  const data = live.data
  return (
    <div className="agn-stack">
      {/* with nothing from the service at all, one error is enough */}
      {(data || settings.saved) && <Power settings={settings} />}
      {live.loading && <Card><Skeleton.List rows={4} /></Card>}
      {!live.loading && !data && <ErrorState error={live.error} onRetry={live.reload} />}
      {data && (
        <>
          <ModelState status={data} />
          <Health status={data} reload={live.reload} />
          <Today status={data} />
          <div className="agn-cols">
            <Week status={data} />
            <TryIt />
          </div>
        </>
      )}
    </div>
  )
}

function Power({ settings }: { settings: SettingsState }) {
  const { t } = useT()
  const words = useErrorText()
  const [asking, setAsking] = useState(false)
  const { saved, busy, conflict, failure, setActive, reload, error } = settings
  if (!saved) return error ? <ErrorState error={error} onRetry={reload} /> : <Card><Skeleton.List rows={1} /></Card>
  const turn = async (on: boolean) => {
    await setActive(on)
    setAsking(false)
  }
  return (
    <Card as="section" className="agn-power">
      <Switch
        label={t('The agent is on')}
        hint={t('When it is off, nobody gets an answer. Admins who send /start are told it is off.')}
        checked={saved.active}
        disabled={busy}
        onChange={(on) => (on ? void turn(true) : setAsking(true))}
      />
      {conflict && (
        <Notice tone="warn" action={<Button size="sm" variant="secondary" onClick={reload}>{t('Load the newest settings')}</Button>}>
          {t('Someone else changed these settings a moment ago. Nothing of yours was saved.')}
        </Notice>
      )}
      {failure && <Notice tone="error">{words(failure)}</Notice>}
      <Confirm
        open={asking}
        title={t('Turn the agent off?')}
        consequence={t('Nobody will get an answer until it is turned on again.')}
        confirmLabel={t('Turn off')}
        danger
        busy={busy}
        onConfirm={() => void turn(false)}
        onClose={() => setAsking(false)}
      />
    </Card>
  )
}

function Health({ status, reload }: { status: AgentStatus; reload: () => void }) {
  const { t } = useT()
  const fail = useFail()
  const [busy, setBusy] = useState(false)
  const check = async () => {
    setBusy(true)
    try {
      await agentApi.check()
      reload()
    } catch (e) {
      fail(e)
    }
    setBusy(false)
  }
  const bot = status.bot.username ? '@' + status.bot.username : undefined
  const reads = status.bot.reads_all_messages
  const privacy = reads === undefined ? undefined : t(reads ? 'Sees every message of a group' : 'Sees only messages that call it')
  return (
    <Card as="section">
      <CardHeader title={t('Service health')} action={<Button size="sm" variant="secondary" loading={busy} onClick={() => void check()}>{t('Check now')}</Button>} />
      <ul className="agn-health">
        <Service label={t('Telegram bot')} check={status.bot} detail={bot} note={privacy} />
        <Service label={t('Language model')} check={status.model} detail={status.model.id} />
        <Service label={t('Web search')} check={status.search} />
        <Service label={t('Browser')} check={status.browser} />
        {status.prices && <Service label={t('Market prices')} check={status.prices} />}
      </ul>
    </Card>
  )
}

function Service({ label, check, detail, note }: { label: string; check: Check; detail?: string; note?: string }) {
  const { t } = useT()
  const duration = useDuration()
  // The bot has no check time of its own; the others have none until checked.
  const unknown = !check.ok && !check.error && !check.checked_at
  return (
    <li>
      <div className="agn-line">
        <b>{label}</b>
        <StatusChip tone={unknown ? 'neutral' : check.ok ? 'ok' : 'danger'}>{t(unknown ? 'Not checked yet' : check.ok ? 'Working' : 'Not working')}</StatusChip>
      </div>
      {detail && <bdi className="agn-sub" dir="ltr">{detail}</bdi>}
      {!check.ok && check.error && <bdi className="agn-error" dir="auto">{check.error === 'not_configured' ? t('Not connected') : check.error}</bdi>}
      {note && <span className="agn-sub">{note}</span>}
      {check.checked_at && (
        <span className="agn-sub">
          {t('Checked {time}', { time: when(check.checked_at, 'relative') })}
          {check.ms ? ' · ' + duration(check.ms) : ''}
        </span>
      )}
    </li>
  )
}

function Today({ status }: { status: AgentStatus }) {
  const { t } = useT()
  const duration = useDuration()
  const { people, answers, failed, avg_ms } = status.today
  return (
    <div className="tiles agn-tiles">
      <Stat label={t('People today')} value={n(people)} />
      <Stat tone="teal" label={t('Answers today')} value={n(answers)} />
      <Stat tone={failed > 0 ? 'danger' : 'plain'} label={t('Failed today')} value={n(failed)} />
      <Stat tone="violet" text label={t('Average time')} value={answers > 0 ? duration(avg_ms) : '—'} />
    </div>
  )
}

// "2026-12-25" is read at noon, so no time zone moves it to another day.
const dayName = (day: string) =>
  new Intl.DateTimeFormat(currentLocale, { month: 'short', day: 'numeric' }).format(new Date(day.slice(0, 10) + 'T12:00:00'))

function Week({ status }: { status: AgentStatus }) {
  const { t } = useT()
  const failed = status.week.reduce((sum, d) => sum + d.failed, 0)
  return (
    <Card as="section">
      <CardHeader title={t('Answers in the last 7 days')} />
      <Bars
        items={status.week.map((d) => ({ label: dayName(d.day), value: d.answers }))}
        format={(v) => n(v)}
        ariaLabel={t('Answers in the last 7 days')}
        emptyText={t('No answers in these 7 days')}
        height={180}
      />
      {failed > 0 && <p className="agn-sub">{t('{n} failed in these 7 days', { n: n(failed) })}</p>}
    </Card>
  )
}
