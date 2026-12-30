import type { BotAI } from '../../aiApi'
import { useT } from '../../i18n'
import { money, n } from '../../lib'
import { LinkButton, Notice, Stat } from '../../ui'

// BotAIMoney is this month's use and the state of the wallet that pays it.
export function BotAIMoney({ ai }: { ai: BotAI }) {
  const { t } = useT()
  const topUp = <LinkButton to="/wallet" size="sm" variant="secondary">{t('Top up your wallet')}</LinkButton>
  return (
    <>
      {ai.balance === 'empty' && (
        <Notice tone="warn" title={t('Your wallet is empty')} action={topUp}>
          {t('Only the AI part stops; the rest of the bot keeps working.')}
        </Notice>
      )}
      {ai.balance === 'unknown' && <Notice tone="info">{t('Your balance could not be read right now.')}</Notice>}
      <div className="tiles ai-tiles">
        <Stat tone="teal" label={t('Cost this month')} text value={money(ai.month_nano, 'TON')} note={t('{n} answers', { n: n(ai.month_calls) })} />
        <Stat tone="blue" label={t('Cost today')} text value={money(ai.today_nano, 'TON')} note={ai.daily_limit_nano ? t('Limit: {amount}', { amount: money(ai.daily_limit_nano, 'TON') }) : t('No daily limit')} />
        <Stat tone="violet" text label={t('Tokens this month')} value={n(ai.month_usage.input_tokens + ai.month_usage.output_tokens)} />
        <Stat tone="plain" label={t('Wallet balance')} text value={ai.balance === 'unknown' ? '—' : money(ai.balance_nano, 'TON')} />
      </div>
    </>
  )
}
