import type { ReactNode } from 'react'
import { can } from '../../../access'
import { useMe } from '../../../App'
import { useT } from '../../../i18n'
import { Link } from '../../../lib'
import type { Names } from '../../../monitorApi'
import { NavTabs, PageHeader, StatusChip } from '../../../ui'
import { STATES } from './words'
import '../../../styles/pages/admin.css'
import '../../../styles/pages/monitor.css'

export const MONITOR = '/admin/monitor'

export type Tab = '' | 'errors' | 'alerts' | 'history' | 'settings'

export function MonitorPage({ tab, children }: { tab: Tab; children: ReactNode }) {
  const { t } = useT()
  const tabs: [Tab, string][] = [['', 'Status now'], ['errors', 'Errors'], ['alerts', 'Alerts'], ['history', 'Past actions'], ['settings', 'Settings']]
  return (
    <>
      <PageHeader title={t('Monitoring')} />
      <NavTabs label={t('Monitoring')} items={tabs.map(([id, label]) => ({ to: id ? `${MONITOR}/${id}` : MONITOR, label: t(label), active: id === tab }))} />
      {children}
    </>
  )
}

export function StateChip({ state }: { state: string }) {
  const { t } = useT()
  const [label, tone] = STATES[state] ?? [state, 'warn' as const]
  return <StatusChip tone={tone}>{t(label)}</StatusChip>
}

// Ltr keeps a log line, id or name readable inside Persian text.
export function Ltr({ children }: { children: ReactNode }) {
  return <bdi className="mon-ltr" dir="ltr">{children}</bdi>
}

// botTitle is how an operator knows a bot: @username, else the instance id.
export function botTitle(names: Names | undefined, id: string) {
  const username = names?.[id]?.username
  return username ? '@' + username : id
}

export const botPath = (id: string) => `${MONITOR}/bots/${encodeURIComponent(id)}`

// BotWho is what stands under a bot's title: its owner, and the instance id
// when the title is not already the id.
export function BotWho({ id, names }: { id: string; names?: Names }) {
  const { t } = useT()
  const me = useMe()
  const bot = names?.[id]
  return (
    <span className="mon-who">
      {bot?.owner && (
        <span>
          {t('Owner')}:{' '}
          {can(me, 'users') ? <Link to={'/admin/users/' + bot.owner}><Ltr>{bot.owner}</Ltr></Link> : <Ltr>{bot.owner}</Ltr>}
        </span>
      )}
      {bot?.username && <span className="mon-id"><Ltr>{id}</Ltr></span>}
    </span>
  )
}

export function BotName({ id, names }: { id: string; names?: Names }) {
  return (
    <span className="mon-bot">
      <span className="mon-who"><Link to={botPath(id)}><b><Ltr>{botTitle(names, id)}</Ltr></b></Link></span>
      <BotWho id={id} names={names} />
    </span>
  )
}

export const toLatin = (s: string) => s.replace(/[۰-۹]/g, (d) => String('۰۱۲۳۴۵۶۷۸۹'.indexOf(d)))
