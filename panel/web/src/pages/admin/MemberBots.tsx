import { useState, type FormEvent } from 'react'
import { Bot, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { ApiError } from '../../api'
import { memberBots, type PoolBot, type Removal } from '../../memberBotsApi'
import { useT } from '../../i18n'
import { describe, n } from '../../lib'
import { Button, Card, CardHeader, Confirm, EmptyState, ErrorState, Field, Notice, PageHeader, SecretInput, Skeleton, StatusChip, useErrorText, useToast } from '../../ui'
import { useLive } from './shared'
import { CapabilityBadges, HelperSteps, HelperSwitch, PosterNumbers, ProbeButton, ProbeNotes, RoleChips, RoleChipsOf, ToggleChip, hasRole, useProbe, type Roles } from './MemberBotsPoster'
import '../../styles/pages/member-bots.css'

const REASONS: Record<string, string> = {
  token_rejected: 'Telegram refused this token.',
  pool_store_off: 'This member service cannot be changed from the panel.',
  env_bot: 'That bot is set in the server settings and cannot be changed here.',
  covers_chats: 'Removing it leaves channels without a member bot. Check again and confirm.',
}

// useProblem puts a failed change into words.
export function useProblem() {
  const { t } = useT()
  const text = useErrorText()
  return (e: unknown) => {
    if (e instanceof ApiError) {
      const why = REASONS[e.reason]
      if (why) return t(why)
      if (e.code === 'already_exists') return t('That bot is already in the pool.')
      if (e.code === 'unavailable' || e.code === 'deadline_exceeded') return t('The member service did not answer')
    }
    return text(describe(e))
  }
}

export function MemberBotsPage() {
  const { t } = useT()
  const list = useLive(() => memberBots.list(), [], 30000)
  return (
    <>
      <PageHeader title={t('Member and helper bots')} lead={t('Bots that count joins, and helpers that post for customers.')} back={{ to: '/admin/ads', label: t('Ads management') }} />
      {list.loading && !list.data && <Skeleton.List rows={3} />}
      {!list.data && list.error && <ErrorState title={t('The member bot list is not available')} error={list.error} onRetry={list.reload} />}
      {list.data && (
        <div className="mbp">
          {list.data.manageable ? (
            <AddBot onDone={list.reload} />
          ) : (
            <Notice tone="warn" title={t('Bots cannot be added here yet')}>{t('The member service has no database or token key. Its current bots are shown read-only.')}</Notice>
          )}
          {list.data.manageable && (list.data.bots.some((b) => hasRole(b, 'poster'))
            ? <HelperSwitch on={!!list.data.poster_on} onDone={list.reload} />
            : <HelperSteps />)}
          <Pool bots={list.data.bots} manageable={!!list.data.manageable} onDone={list.reload} />
        </div>
      )}
    </>
  )
}

function AddBot({ onDone }: { onDone: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const problem = useProblem()
  const [token, setToken] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [roles, setRoles] = useState<Roles>({ member: true, poster: false })

  async function add(e: FormEvent) {
    e.preventDefault()
    if (busy || !token.trim()) return
    setBusy(true)
    setError(null)
    try {
      const r = await memberBots.add(token.trim(), roles)
      setToken('')
      toast('ok', t('@{name} was added', { name: r.bot.username }))
      onDone()
    } catch (err) {
      setError(problem(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card>
      <CardHeader title={t('Add a bot')} />
      <form className="mbp-add" onSubmit={add}>
        <Field label={t('Bot token')} hint={t('From BotFather. It is sent once, stored encrypted and never shown again.')} error={error}>
          <SecretInput value={token} onChange={(e) => setToken(e.target.value)} />
        </Field>
        <div className="mbp-add-actions">
          <RoleChips roles={roles} onChange={setRoles} />
          <Button type="submit" icon={Plus} loading={busy} disabled={!token.trim()}>{t('Add bot')}</Button>
        </div>
      </form>
    </Card>
  )
}

function Pool({ bots, manageable, onDone }: { bots: PoolBot[]; manageable: boolean; onDone: () => void }) {
  const { t } = useT()
  const [removing, setRemoving] = useState<PoolBot | null>(null)
  if (bots.length === 0) return <Card><EmptyState icon={Bot} title={t('No member bots yet')} /></Card>
  return (
    <Card>
      <CardHeader title={t('Bots')} />
      <ul className="mb-list mb-pool">
        {bots.map((b, i) => (
          <Row key={b.id || 'env' + i} bot={b} index={i} manageable={manageable} onDone={onDone} onRemove={() => setRemoving(b)} />
        ))}
      </ul>
      {removing && <RemoveBot bot={removing} onClose={() => setRemoving(null)} onDone={onDone} />}
    </Card>
  )
}

function Row({ bot, index, manageable, onDone, onRemove }: { bot: PoolBot; index: number; manageable: boolean; onDone: () => void; onRemove: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const problem = useProblem()
  const probe = useProbe(bot, onDone)
  const [busy, setBusy] = useState<'test' | 'suggest' | null>(null)
  const mine = manageable && bot.source === 'panel' && !!bot.id
  const name = bot.username
  const poster = hasRole(bot, 'poster')

  async function run(what: 'test' | 'suggest', call: () => Promise<unknown>, done: string) {
    setBusy(what)
    try {
      await call()
      toast('ok', t(done, { name }))
      onDone()
    } catch (e) {
      toast('error', problem(e))
    } finally {
      setBusy(null)
    }
  }

  return (
    <li className="mb-row mbp-row">
      <div className="mbp-main">
        <span className="mb-who">
          <Bot aria-hidden size={16} />
          {name ? <bdi dir="ltr">@{name}</bdi> : <span>{t('Server bot {n}', { n: n(index + 1) })}</span>}
        </span>
        <StatusChip tone={bot.healthy ? 'ok' : 'danger'}>{bot.healthy ? t('Healthy') : t('Not responding')}</StatusChip>
        <span className="mb-load">
          {hasRole(bot, 'member') && <span>{t('{n} channels', { n: n(bot.chats) })}</span>}
          {hasRole(bot, 'member') && <span>{t('{n} checks per hour', { n: n(bot.checks_per_hour) })}</span>}
          {poster && <PosterNumbers bot={bot} />}
        </span>
      </div>
      <div className="mbp-roles">
        <RoleChipsOf bot={bot} manageable={manageable} onDone={onDone} />
        {mine && hasRole(bot, 'member') && (
          <ToggleChip on={!!bot.suggest} disabled={busy !== null} label={t('Suggested')}
            onToggle={(on) => run('suggest', () => memberBots.suggest(bot.id!, on), on ? '@{name} is offered to advertisers' : '@{name} is no longer offered to advertisers')} />
        )}
      </div>
      {poster && <CapabilityBadges bot={bot} />}
      <div className="mbp-actions">
        {poster && manageable && !!bot.id && <ProbeButton probe={probe} />}
        {mine && (
          <>
            <Button variant="secondary" size="sm" icon={RefreshCw} loading={busy === 'test'} onClick={() => run('test', () => memberBots.test(bot.id!), '@{name} answers')}>
              {t('Test bot')}
            </Button>
            <Button variant="danger" size="sm" icon={Trash2} onClick={onRemove}>{t('Remove')}</Button>
          </>
        )}
        {bot.source !== 'panel' && <span className="mbp-why">{t('From the server settings: it cannot be removed here')}</span>}
      </div>
      {probe.reply && <ProbeNotes bot={bot} reply={probe.reply} />}
    </li>
  )
}

const risky = (r: Removal) => r.chats > 0 || r.publisher_channels > 0 || r.unchecked > 0

function RemoveBot({ bot, onClose, onDone }: { bot: PoolBot; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const problem = useProblem()
  const risk = useLive(() => memberBots.removal(bot.id!), [bot.id])
  const [busy, setBusy] = useState(false)
  const r = risk.data

  async function remove() {
    if (!r) return
    setBusy(true)
    try {
      await memberBots.remove(bot.id!, risky(r))
      toast('ok', t('@{name} was removed', { name: bot.username }))
      onClose()
      onDone()
    } catch (e) {
      toast('error', problem(e))
      risk.reload()
    } finally {
      setBusy(false)
    }
  }

  return (
    <Confirm
      open
      title={t('Remove @{name}?', { name: bot.username })}
      confirmLabel={r && risky(r) ? t('Remove anyway') : t('Remove from pool')}
      busy={busy || !r}
      onConfirm={remove}
      onClose={onClose}
      body={
        <div className="mbp-risk">
          <p>{t('Its token is deleted. To bring it back you need the token again.')}</p>
          {!r && !risk.error && <p>{t('Checking what depends on this bot…')}</p>}
          {!r && risk.error && <ErrorState title={t('The member service did not answer')} error={risk.error} onRetry={risk.reload} />}
          {r && <Consequences r={r} />}
        </div>
      }
    />
  )
}

function Consequences({ r }: { r: Removal }) {
  const { t } = useT()
  const unchecked = !r.campaigns_checked
  if (!risky(r) && !unchecked) return <Notice tone="ok">{t('No channel depends on this bot alone.')}</Notice>
  return (
    <Notice tone="warn" title={r.chats > 0 ? t('Only this bot covers {n} channels', { n: n(r.chats) }) : undefined}>
      <ul>
        {r.campaigns.length > 0 && <li>{t('Campaigns that will stop counting: {names}', { names: r.campaigns.join('، ') })}</li>}
        {r.lock_chats > 0 && <li>{t('Channels with join locks that can no longer be checked: {n}', { n: n(r.lock_chats) })}</li>}
        {r.publisher_channels > 0 && <li>{t('Channels this bot posts ads in: {n}', { n: n(r.publisher_channels) })}</li>}
        {r.unchecked > 0 && <li>{t('Channels that could not be checked: {n}', { n: n(r.unchecked) })}</li>}
        {unchecked && <li>{t('Running campaigns could not be checked.')}</li>}
      </ul>
      {risky(r) && <p>{t('Add another member bot to these channels first, or remove it anyway.')}</p>}
    </Notice>
  )
}
