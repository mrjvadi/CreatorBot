import { useState } from 'react'
import { Sparkles } from 'lucide-react'
import type { BotAI } from '../../aiApi'
import { useT } from '../../i18n'
import { Button, Card, CardHeader, Dialog, Field, Notice, StatusChip, TextInput } from '../../ui'
import { Prices } from './Prices'
import { useBotSwitch } from './useBotSwitch'

export function BotAISwitch({ id, ai, onChange, onFailed }: { id: string; ai: BotAI; onChange: (v: BotAI) => void; onFailed: () => void }) {
  const { t } = useT()
  const s = useBotSwitch(id, ai, onChange, onFailed)
  const [asking, setAsking] = useState(false)
  const priced = ai.service_on && ai.prices_available && ai.models.length > 0
  return (
    <Card as="section">
      <CardHeader title={t('AI assistant')} lead={t('Paid from your wallet, only for what the assistant answers.')}
        action={<StatusChip tone={ai.on ? 'ok' : 'neutral'}>{ai.on ? t('On') : t('Off')}</StatusChip>} />
      {!ai.service_on && <Notice tone="info">{t('The platform has paused AI for now. Your bot’s other features keep working.')}</Notice>}
      {ai.service_on && !ai.prices_available && <Notice tone="warn">{t('Prices are not available right now, so AI cannot answer. Try again later.')}</Notice>}
      {priced && (
        <>
          <h3 className="ai-sub">{t('Price per million tokens')}</h3>
          <Prices models={ai.models} />
        </>
      )}
      <form className="ai-limit" noValidate onSubmit={(e) => { e.preventDefault(); if (ai.enabled) void s.send(true) }}>
        <Field label={t('Daily spending limit (TON)')} optional hint={t('Empty means no limit.')} error={s.limitError}>
          <TextInput ltr inputMode="decimal" value={s.limit} onChange={(e) => s.setLimit(e.target.value)} />
        </Field>
        {ai.enabled && <Button type="submit" variant="secondary" loading={s.busy === 'on'} disabled={!s.changed}>{t('Save limit')}</Button>}
      </form>
      {s.error && <Notice tone="error">{s.error}</Notice>}
      <div>
        {ai.enabled ? (
          <Button variant="danger" loading={s.busy === 'off'} onClick={() => void s.send(false)}>{t('Turn AI off')}</Button>
        ) : (
          <Button icon={Sparkles} disabled={!priced} disabledReason={priced ? undefined : t('AI can be turned on once prices are available.')} onClick={() => { if (s.valid()) setAsking(true) }}>
            {t('Turn AI on')}
          </Button>
        )}
      </div>
      <Dialog open={asking} onClose={() => setAsking(false)} title={t('Turn AI on?')} icon={Sparkles}
        actions={
          <>
            <Button variant="secondary" onClick={() => setAsking(false)}>{t('Cancel')}</Button>
            <Button loading={s.busy === 'on'} onClick={() => void s.send(true).then(() => setAsking(false))} data-initial="">{t('Turn AI on')}</Button>
          </>
        }>
        <p>{t('Each answer is charged to your wallet at these prices (per million tokens). Prices follow the TON rate.')}</p>
        <Prices models={ai.models} />
      </Dialog>
    </Card>
  )
}
