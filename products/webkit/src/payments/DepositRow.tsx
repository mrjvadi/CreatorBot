import { Link2 } from 'lucide-react'
import { useT } from '../i18n'
import { when } from '../lib'
import type { Deposit } from './api'
import { amount } from './money'
import { DEPOSITS } from './words'

export function DepositRow({ deposit: d, canReview, onAttach }: { deposit: Deposit; canReview: boolean; onAttach: () => void }) {
  const { t } = useT()
  const status = DEPOSITS[d.status]
  const sum = d.amount_rial > 0 ? amount(Math.round(d.amount_rial / 10), 'IRT', t) : t('Amount not read')
  return (
    <li className="pay-deposit">
      <div className="pay-main">
        <span className="pay-line">
          <strong className="num">{sum}</strong>
          <span className={'pill ' + status.tone}>{t(status.label)}</span>
        </span>
        <span className="pay-line muted small">
          <span>{[d.bank, d.sender].filter(Boolean).join(' · ') || d.source}</span>
          <span>{when(d.received_at)}</span>
        </span>
        {d.note_text && <span className="pay-reason small">{d.note_text}</span>}
        {d.payment_code && (
          <span className="small">
            {t('Payment')} <span className="ltr pay-code">{d.payment_code}</span>
          </span>
        )}
        {d.body && (
          <details className="pay-sms">
            <summary>{t('Read the SMS')}</summary>
            <p dir="auto">{d.body}</p>
          </details>
        )}
      </div>
      {canReview && d.status !== 'matched' && d.amount_rial > 0 && (
        <button type="button" className="secondary sm" onClick={onAttach}>
          <Link2 aria-hidden /> {t('Attach to a payment')}
        </button>
      )}
    </li>
  )
}
