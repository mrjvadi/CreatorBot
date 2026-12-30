import { useState } from 'react'
import { aiApi, type BotAI } from '../../aiApi'
import { formatScaled, NANO_DIGITS, parseScaled } from '../../aiUnits'
import { useT } from '../../i18n'
import { useToast } from '../../ui'
import { useAIError } from './shared'

// useBotSwitch holds the daily-limit field and sends the switch with it.
export function useBotSwitch(id: string, ai: BotAI, onChange: (v: BotAI) => void, onFailed: () => void) {
  const { t } = useT()
  const toast = useToast()
  const errText = useAIError()
  const saved = ai.daily_limit_nano ?? 0
  const [limit, setLimit] = useState(saved ? formatScaled(saved, NANO_DIGITS) : '')
  const [busy, setBusy] = useState<'on' | 'off' | null>(null)
  const [error, setError] = useState('')
  const [limitError, setLimitError] = useState<string | null>(null)
  const nano = limit.trim() === '' ? 0 : parseScaled(limit, NANO_DIGITS)

  function valid(): boolean {
    setLimitError(nano === null ? t('Enter an amount in TON.') : null)
    return nano !== null
  }
  async function send(enabled: boolean) {
    // Switching off must work whatever is in the field.
    if (enabled && !valid()) return
    setBusy(enabled ? 'on' : 'off')
    setError('')
    try {
      onChange(await aiApi.botSwitch(id, enabled, enabled ? (nano as number) : saved))
      toast('ok', t(!enabled ? 'AI is off' : ai.enabled ? 'Limit saved' : 'AI is on'))
    } catch (e) {
      setError(errText(e))
      onFailed()
    } finally {
      setBusy(null)
    }
  }
  return { limit, setLimit, busy, error, limitError, changed: nano !== saved, valid, send }
}
