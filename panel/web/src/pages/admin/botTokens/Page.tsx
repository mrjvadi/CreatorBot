import { botTokens, type TokenBot } from '../../../botTokensApi'
import { useT } from '../../../i18n'
import { navigate } from '../../../lib'
import { ErrorState, Notice, PageHeader, Skeleton, Tabs } from '../../../ui'
import { useLive } from '../shared'
import { Current } from './Current'
import { Replace } from './Replace'
import { BOT_NAMES, BOT_ORDER } from './words'
import '../../../styles/pages/bot-tokens.css'

export function BotTokensPage({ bot }: { bot?: string }) {
  const { t } = useT()
  // Refreshed often enough to watch the services switch.
  const list = useLive(botTokens.list, [], 5000)
  const chosen: TokenBot = BOT_ORDER.find((b) => b === bot) ?? 'wallet'
  const view = list.data?.bots.find((b) => b.bot === chosen)
  return (
    <>
      <PageHeader title={t('Bot tokens')} back={{ to: '/admin/platform-bots', label: t('Platform bots') }} />
      <Tabs label={t('Platform bots')} value={chosen} onChange={(id) => navigate(`/admin/bot-tokens/${id}`)} items={BOT_ORDER.map((id) => ({ id, label: t(BOT_NAMES[id]) }))} />
      {list.loading && !list.data && <Skeleton.List rows={3} />}
      {!list.data && list.error && <ErrorState title={t('The token list is not available')} error={list.error} onRetry={list.reload} />}
      {list.data && !list.data.ready && <Notice tone="warn" title={t('Nothing can be saved yet')}>{t('Set PLATFORMBOT_TOKEN_KEY on the platform bots service and on the services that use it.')}</Notice>}
      {view && (
        <div className="btok">
          <Current bot={view} onDone={list.reload} />
          {/* A bot's own form: what was typed for one never reaches another. */}
          <Replace key={view.bot} bot={view} ready={list.data!.ready} onDone={list.reload} />
        </div>
      )}
    </>
  )
}
