import { useT } from '../i18n'
import type { PayState } from './api'
import { STATES } from './words'

export function StatePill({ state }: { state: PayState }) {
  const { t } = useT()
  const s = STATES[state]
  const Icon = s.icon
  return (
    <span className={'pill ' + s.tone}>
      <Icon aria-hidden /> {t(s.label)}
    </span>
  )
}
