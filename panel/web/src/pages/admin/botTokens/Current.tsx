import { useState } from 'react'
import { Undo2 } from 'lucide-react'
import { botTokens, type BotToken, type TokenService } from '../../../botTokensApi'
import { useT } from '../../../i18n'
import { Button, Card, CardHeader, Confirm, DateText, Notice, StatusChip, useToast } from '../../../ui'
import { BOT_NAMES, consequences, SERVICE_NAMES, useProblem } from './words'

export function Current({ bot, onDone }: { bot: BotToken; onDone: () => void }) {
  const { t } = useT()
  return (
    <Card>
      <CardHeader
        title={bot.username ? <bdi dir="ltr">@{bot.username}</bdi> : t('The bot has not answered yet')}
        lead={t(BOT_NAMES[bot.bot])}
        action={<StatusChip tone={bot.saved ? 'info' : 'neutral'}>{bot.saved ? t('Saved in the panel') : t('From the server settings')}</StatusChip>}
      />
      <dl className="btok-facts">
        <dt>{t('Bot id')}</dt>
        <dd><bdi dir="ltr">{bot.bot_id || '—'}</bdi></dd>
        {bot.saved_at && (
          <>
            <dt>{t('Saved on')}</dt>
            <dd><DateText iso={bot.saved_at} style="datetime" /></dd>
            <dt>{t('Saved by')}</dt>
            <dd><bdi dir="ltr">{bot.saved_by}</bdi></dd>
          </>
        )}
      </dl>
      <ul className="btok-services" aria-label={t('Services that use this token')}>
        {bot.services.map((s) => (
          <li key={s.name}>
            <span>{t(SERVICE_NAMES[s.name] ?? s.name)}</span>
            <ServiceState s={s} />
          </li>
        ))}
      </ul>
      {bot.previous && <Back bot={bot} onDone={onDone} />}
    </Card>
  )
}

function ServiceState({ s }: { s: TokenService }) {
  const { t } = useT()
  if (s.problem === 'rejected') return <StatusChip tone="danger">{t('Telegram refused it, old one kept')}</StatusChip>
  if (s.problem === 'revoked') return <StatusChip tone="danger">{t('Telegram no longer accepts this token')}</StatusChip>
  if (s.problem === 'cannot_open') return <StatusChip tone="danger">{t('Wrong or missing token key')}</StatusChip>
  if (!s.seen_at) return <StatusChip tone="neutral">{t('Has not asked yet')}</StatusChip>
  if (!s.running) return <StatusChip tone="warn">{t('Not answering')}</StatusChip>
  return s.applied ? <StatusChip tone="ok">{t('Up to date')}</StatusChip> : <StatusChip tone="info">{t('Switching…')}</StatusChip>
}

function Back({ bot, onDone }: { bot: BotToken; onDone: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const problem = useProblem()
  const [asking, setAsking] = useState(false)
  const [busy, setBusy] = useState(false)
  const prev = bot.previous!
  const name = prev.username ? '@' + prev.username : t('the server’s token')

  async function back() {
    setBusy(true)
    try {
      // Confirm has already compared what was typed.
      await botTokens.back(bot.bot, prev.same_bot ? '' : prev.username || 'ok', bot.revision)
      toast('ok', t('Went back to the previous token'))
      onDone()
    } catch (e) {
      toast('error', problem(e))
      onDone()
    } finally {
      setBusy(false)
      setAsking(false)
    }
  }

  return (
    <div className="btok-back">
      <Button variant="secondary" size="sm" icon={Undo2} onClick={() => setAsking(true)}>{t('Go back to the previous token')}</Button>
      <span><bdi dir="ltr">{name}</bdi></span>
      <Confirm
        open={asking}
        title={t('Go back to the previous token?')}
        confirmLabel={t('Go back')}
        busy={busy}
        danger={!prev.same_bot}
        typeToConfirm={!prev.same_bot && prev.username ? prev.username : undefined}
        onConfirm={back}
        onClose={() => setAsking(false)}
        body={
          <>
            {prev.env && <p>{t('The services use the token in the server settings again. It cannot be checked from here.')}</p>}
            {prev.same_bot ? <p>{t('The same bot: nothing changes for people.')}</p> : (
              <Notice tone="warn" title={t('This is another bot')}>
                <ul>{consequences(bot.bot).map((c) => <li key={c}>{t(c)}</li>)}</ul>
              </Notice>
            )}
          </>
        }
      />
    </div>
  )
}
