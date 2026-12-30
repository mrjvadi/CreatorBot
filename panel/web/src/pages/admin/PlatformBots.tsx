import { useState } from 'react'
import { Bot, Download, KeyRound, Keyboard, Megaphone, SlidersHorizontal, Sparkles, Wallet, type LucideIcon } from 'lucide-react'
import { platformBots, type PlatformBot } from '../../platformBotsApi'
import { useT } from '../../i18n'
import { describe, n, useLoad } from '../../lib'
import { Button, Card, Confirm, ErrorState, LinkButton, Notice, PageHeader, Skeleton, useErrorText } from '../../ui'
import '../../styles/pages/platform-bots.css'

const BOTS: Record<PlatformBot['bot'], { name: string; does: string; icon: LucideIcon }> = {
  creator: { name: 'Creator bot', does: 'Renting and renewing bots', icon: Bot },
  wallet: { name: 'Wallet bot', does: 'Top-ups, transfers and withdrawals', icon: Wallet },
  ads: { name: 'Ads bot', does: 'Advertising campaigns', icon: Megaphone },
}

export function PlatformBotsPage() {
  const { t } = useT()
  const [list, reload] = useLoad(platformBots.list, [])
  const [asking, setAsking] = useState<PlatformBot['bot'] | null>(null)
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<{ tone: 'ok' | 'error'; text: string } | null>(null)
  const errorText = useErrorText()

  async function bringIn() {
    if (!asking || busy) return
    setBusy(true)
    try {
      const r = await platformBots.importHistory(asking)
      setResult({ tone: 'ok', text: t(BOTS[asking].name) + ': ' + t('{found} found, {added} new', { found: n(r.found), added: n(r.added) }) })
    } catch (e) {
      setResult({ tone: 'error', text: errorText(describe(e)) })
    } finally {
      setBusy(false)
      setAsking(null)
    }
  }

  return <>
    <PageHeader title={t('Platform bots')} lead={t('Settings of the platform’s own Telegram bots.')}
      action={<LinkButton to="/admin/bot-tokens" size="sm" variant="secondary" icon={KeyRound}>{t('Bot tokens')}</LinkButton>} />
    {result && <Notice tone={result.tone} onDismiss={() => setResult(null)}>{result.text}</Notice>}
    {list.state === 'loading' && <Skeleton.Page />}
    {list.state === 'error' && <ErrorState error={list.error} onRetry={reload} />}
    {list.state === 'ok' && <>
      {!list.data.configured && <Notice tone="warn" title={t('The platform bots service is not set up')}>{t('Set PLATFORMBOTS_ADMIN_URL on the panel to open these settings.')}</Notice>}
      <div className="pbots">
        {list.data.items.map(({ bot, path }) => {
          const b = BOTS[bot]
          const Icon = b.icon
          return (
            <Card as="article" key={bot} className="pbots-item">
              <header className="pbots-head">
                <span className="pbots-icon"><Icon size={18} aria-hidden /></span>
                <div>
                  <h2>{t(b.name)}</h2>
                  <p>{t(b.does)}</p>
                </div>
              </header>
              {list.data.configured && <div className="pbots-actions">
                <LinkButton href={path} size="sm" icon={SlidersHorizontal}>{t('Open settings')}</LinkButton>
                <LinkButton to={`/admin/bot-tokens/${bot}`} variant="secondary" size="sm" icon={KeyRound}>{t('Token')}</LinkButton>
                <Button variant="secondary" size="sm" icon={Download} onClick={() => setAsking(bot)}>{t('Bring in earlier users')}</Button>
              </div>}
            </Card>
          )
        })}
        {list.data.agent_buttons && <Card as="article" className="pbots-item">
          <header className="pbots-head">
            <span className="pbots-icon"><Sparkles size={18} aria-hidden /></span>
            <div>
              <h2>Nil</h2>
              <p>{t('The platform’s assistant: the buttons of its menus')}</p>
            </div>
          </header>
          <div className="pbots-actions">
            <LinkButton href={list.data.agent_buttons} size="sm" icon={Keyboard}>{t('Buttons')}</LinkButton>
          </div>
        </Card>}
      </div>
      <p className="pbots-note">{t('Only platform admins can open these for now. Separate admins for each bot come with the admins section.')}</p>
    </>}
    <Confirm open={asking !== null} danger={false} busy={busy} title={t('Bring in earlier users?')} confirmLabel={t('Bring in')}
      body={<p>{t('People the platform already knows for this bot are added under “from history”. It does not mean the bot can message them.')}</p>}
      onConfirm={bringIn} onClose={() => setAsking(null)} />
  </>
}
