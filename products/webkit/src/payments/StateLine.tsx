// Is this method offered, and if not, what is missing.
import { AlertTriangle, CheckCircle2, CircleSlash } from 'lucide-react'
import { useT } from '../i18n'
import type { Kind, Method } from './api'
import { worded } from './form'

export function StateLine({ kind, method }: { kind: Kind; method: Method | undefined }) {
  const { t } = useT()
  const off = !method || method.reason === 'pay.not_ready.off'
  return (
    <span className="pay-state">
      {method?.ready && !method.problem ? (
        <span className="pill ok">
          <CheckCircle2 aria-hidden /> {t('Ready')}
        </span>
      ) : off ? (
        <span className="pill">
          <CircleSlash aria-hidden /> {t('Off for customers')}
        </span>
      ) : (
        <span className="pill warn">
          <AlertTriangle aria-hidden /> {worded(method.reason_text, t(method.problem ? 'Check the settings' : 'Not ready'))}
        </span>
      )}
      {kind.unproven && <span className="pill violet">{t('Not yet tested by us')}</span>}
      {method?.problem && (
        <span className="pay-problem" role="status">
          {t('The gateway refused the settings: {reason}', { reason: method.problem })}
        </span>
      )}
    </span>
  )
}
