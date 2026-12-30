import { useCallback } from 'react'
import { useT } from '../../../i18n'
import { n } from '../../../lib'

export function useDuration() {
  const { t } = useT()
  return useCallback(
    (ms: number) => (ms < 1000 ? t('{ms} ms', { ms: n(ms) }) : t('{s} s', { s: n(ms / 1000, { maximumFractionDigits: 1 }) })),
    [t],
  )
}
