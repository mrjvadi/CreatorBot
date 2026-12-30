import { useState } from 'react'
import { Check, ScanSearch } from 'lucide-react'
import { memberBots, type BotRole, type Capability, type PoolBot, type ProbeReply } from '../../memberBotsApi'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { Button, Card, Notice, StatusChip, Switch, useToast } from '../../ui'
import { useProblem } from './MemberBots'

// The poster role of the pool's bots: what a bot is for, what it may send, how
// busy it is, and the platform switch of posting through helpers.

export type Roles = { member: boolean; poster: boolean }

// A member service without roles has member bots only.
export const hasRole = (bot: PoolBot, role: BotRole) => (bot.roles ? bot.roles.includes(role) : role === 'member')

export function ToggleChip({ on, disabled, label, onToggle }: { on: boolean; disabled?: boolean; label: string; onToggle: (on: boolean) => void }) {
  return (
    <button type="button" className="mbp-chip" aria-pressed={on} disabled={disabled} onClick={() => onToggle(!on)}>
      {on && <Check aria-hidden />}
      {label}
    </button>
  )
}

// A bot needs one role, so the only one that is on cannot be turned off; why it
// cannot is said in words beside the chips.
export function RoleChips({ roles, onChange, disabled, why }: { roles: Roles; onChange: (r: Roles) => void; disabled?: boolean; why?: string }) {
  const { t } = useT()
  const only = !roles.member || !roles.poster
  return (
    <span className="mbp-chips" role="group" aria-label={t('Roles')}>
      <ToggleChip label={t('Counts members')} on={roles.member} disabled={disabled || !roles.poster} onToggle={(member) => onChange({ ...roles, member })} />
      <ToggleChip label={t('Helper')} on={roles.poster} disabled={disabled || !roles.member} onToggle={(poster) => onChange({ ...roles, poster })} />
      {(why || only) && <span className="mbp-why">{why ? t(why) : t('At least one role stays on')}</span>}
    </span>
  )
}

export function RoleChipsOf({ bot, manageable, onDone }: { bot: PoolBot; manageable: boolean; onDone: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const problem = useProblem()
  const [busy, setBusy] = useState(false)
  const editable = manageable && !!bot.id && !!bot.roles

  async function change(r: Roles) {
    setBusy(true)
    try {
      await memberBots.roles(bot.id!, r.member, r.poster)
      toast('ok', t('Roles of @{name} were saved', { name: bot.username }))
      onDone()
    } catch (e) {
      toast('error', problem(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <RoleChips roles={{ member: hasRole(bot, 'member'), poster: hasRole(bot, 'poster') }} onChange={change}
      disabled={busy || !editable} why={editable ? undefined : 'Set in the server settings'} />
  )
}

export function PosterNumbers({ bot }: { bot: PoolBot }) {
  const { t } = useT()
  return (
    <>
      <span>{t('Helper in {n} chats', { n: n(bot.poster_chats ?? 0) })}</span>
      <span>{t('{n} posts in the last hour', { n: n(bot.posts_per_hour ?? 0) })}</span>
    </>
  )
}

const CAPABILITY = {
  yes: { tone: 'ok', label: 'Sends it' },
  no: { tone: 'danger', label: 'Cannot send it' },
  unknown: { tone: 'warn', label: 'Not checked' },
} as const

// The four facts of premium emoji, one badge each: the icon and the colour say
// yes, no or not checked, and the words are there for a reader and a tooltip.
export function CapabilityBadges({ bot }: { bot: PoolBot }) {
  const { t } = useT()
  const facts: [string, Capability | undefined][] = [
    ['Text in groups', bot.emoji_groups], ['Text in channels', bot.emoji_channels],
    ['Button in groups', bot.icon_groups], ['Button in channels', bot.icon_channels],
  ]
  return (
    <ul className="mbp-caps" aria-label={t('Premium emoji this bot can send')}>
      {facts.map(([what, value]) => {
        const c = CAPABILITY[value ?? 'unknown']
        return (
          <li key={what} title={`${t(what)}: ${t(c.label)}`}>
            <StatusChip tone={c.tone}>
              {t(what)}
              <span className="sr">: {t(c.label)}</span>
            </StatusChip>
          </li>
        )
      })}
    </ul>
  )
}

export function useProbe(bot: PoolBot, onDone: () => void) {
  const toast = useToast()
  const problem = useProblem()
  const [busy, setBusy] = useState(false)
  const [reply, setReply] = useState<ProbeReply | null>(null)

  async function run() {
    setBusy(true)
    setReply(null)
    try {
      setReply(await memberBots.probe(bot.id!))
      onDone()
    } catch (e) {
      toast('error', problem(e))
    } finally {
      setBusy(false)
    }
  }
  return { busy, reply, run }
}

export function ProbeButton({ probe }: { probe: ReturnType<typeof useProbe> }) {
  const { t } = useT()
  return <Button variant="secondary" size="sm" icon={ScanSearch} loading={probe.busy} onClick={probe.run}>{t('Check again')}</Button>
}

export function ProbeNotes({ bot, reply }: { bot: PoolBot; reply: ProbeReply }) {
  const { t } = useT()
  const link = <a href={`https://t.me/${bot.username}`} target="_blank" rel="noreferrer"><bdi dir="ltr">@{bot.username}</bdi></a>
  const notes: string[] = []
  if (reply.groups_reason === 'needs_start') notes.push('Press Start on the bot yourself, then check again.')
  if (reply.groups_reason === 'refused') notes.push('Telegram refused the test message to you.')
  if (reply.channels_reason === 'needs_channel') notes.push('To check channels, make the bot an admin of a channel you administer. A test message is posted there and deleted at once.')
  if (reply.channels_reason === 'refused') notes.push('Telegram refused the test message in the channel.')
  if (notes.length === 0) return <div role="status" className="mbp-note"><Notice tone="ok">{t('Checked.')}</Notice></div>
  return (
    <div role="status" className="mbp-note">
      <Notice tone="warn" title={t('Some of it could not be checked')}>
        <ul>{notes.map((note) => <li key={note}>{t(note)}</li>)}</ul>
        {link}
      </Notice>
    </div>
  )
}

export function HelperSteps() {
  const { t } = useT()
  return (
    <Notice tone="info" title={t('To post for customers, add a helper bot')}>
      <ol className="mbp-steps">
        <li>{t('Make a bot in BotFather with an account that has Telegram Premium.')}</li>
        <li>{t('Paste its token above.')}</li>
        <li>{t('Choose «Helper» and add it.')}</li>
      </ol>
    </Notice>
  )
}

export function HelperSwitch({ on, onDone }: { on: boolean; onDone: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const problem = useProblem()
  const [busy, setBusy] = useState(false)

  async function change(next: boolean) {
    setBusy(true)
    try {
      await memberBots.posterSwitch(next)
      toast('ok', t(next ? 'Helper bots are on' : 'Helper bots are off'))
      onDone()
    } catch (e) {
      toast('error', problem(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card>
      <Switch label={t('Posting through helper bots')} checked={on} disabled={busy} onChange={change}
        hint={t('When off, customers see nothing about helper bots and no helper posts.')} />
    </Card>
  )
}
