import { RefreshCw } from 'lucide-react'
import type { AISettingsView } from '../../../aiApi'
import { rateState } from '../../../aiUnits'
import { useT } from '../../../i18n'
import { n, when } from '../../../lib'
import { Button, Notice } from '../../../ui'
import { usd } from './format'

// RateStatus says how old the saved rate is and warns before it stops being
// used: with no current rate every AI call is refused.
export function RateStatus({ view, busy, onConfirm }: { view: AISettingsView; busy: boolean; onConfirm: () => void }) {
  const { t } = useT()
  const s = view.settings
  const set = s.rate_set_unix ?? 0
  const state = rateState(s.rate_nano_usd_per_ton, set, s.rate_ttl_seconds, view.now_unix)
  if (state === 'missing') return <Notice tone="warn" title={t('No TON rate is set')}>{t('AI calls are refused until a rate is saved.')}</Notice>
  const left = Math.max(1, Math.ceil((set + s.rate_ttl_seconds - view.now_unix) / 60))
  const age = when(new Date(Date.now() - (view.now_unix - set) * 1000).toISOString(), 'relative')
  const title = state === 'stale' ? t('The TON rate is out of date') : state === 'soon' ? t('The TON rate expires in {n} minutes', { n: n(left) }) : t('The TON rate is current')
  return (
    <Notice
      tone={state === 'stale' ? 'error' : state === 'soon' ? 'warn' : 'ok'}
      title={title}
      action={
        <Button size="sm" variant="secondary" icon={RefreshCw} loading={busy} onClick={onConfirm}>
          {t('Confirm the same rate again')}
        </Button>
      }
    >
      {t('1 TON = {usd} dollars, saved {age}.', { usd: usd(s.rate_nano_usd_per_ton), age })}
      {state === 'stale' && <> {t('AI calls are refused until a rate is saved.')}</>}
    </Notice>
  )
}
