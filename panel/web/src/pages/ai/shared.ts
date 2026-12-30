import { useCallback } from 'react'
import { ApiError } from '../../api'
import { useT } from '../../i18n'
import { describe } from '../../lib'
import { useErrorText } from '../../ui'

export const AI_NOT_RUNNING = 'ai_not_running'

// Keys of the sentences for the hub's stable reasons.
const REASONS: Record<string, string> = {
  ai_not_running: 'AI is not switched on for the platform yet',
  ai_no_reply: 'The AI service did not answer. Refresh the page and check whether the change was applied.',
  ai_not_supported: 'This bot does not support AI.',
  bot_not_ready: 'The bot is not ready yet. Try again when it is running.',
  bot_refused_key: 'The bot did not accept the AI key, so AI stayed off. Try again in a few minutes.',
  bot_refused_key_still_on: 'The bot did not accept the AI key, and switching off again did not work either. Turn AI off and on again.',
  unknown_upstream: 'That upstream is not configured on the AI server.',
  bad_value: 'One of the values is out of range.',
  creator_unavailable: 'This part is not available right now. Try again in a moment.',
  wallet_unavailable: 'This part is not available right now. Try again in a moment.',
}

export function useAIError(): (e: unknown) => string {
  const { t } = useT()
  const text = useErrorText()
  return useCallback(
    (e) => {
      const key = e instanceof ApiError ? REASONS[e.reason] : undefined
      return key ? t(key) : text(describe(e))
    },
    [t, text],
  )
}
