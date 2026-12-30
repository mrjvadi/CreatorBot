import { ChevronLeft } from 'lucide-react'
import { useT } from '../i18n'
import { when } from '../lib'
import type { Payment } from './api'
import { amount } from './money'
import { StatePill } from './StatePill'

export function PaymentRow({ payment: p, onOpen }: { payment: Payment; onOpen: () => void }) {
  const { t } = useT()
  return (
    <li>
      <button type="button" className="pay-item" onClick={onOpen}>
        <span className="pay-main">
          <span className="pay-line">
            <strong>{p.title || p.kind_label}</strong>
            <strong className="num">{amount(p.price, p.currency, t)}</strong>
          </span>
          <span className="pay-line muted small">
            <span>
              <span className="ltr pay-code">{p.code}</span> · {p.kind_label}
            </span>
            <span>{when(p.created_at)}</span>
          </span>
          <span className="pay-state">
            <StatePill state={p.state} />
            {p.test && <span className="pill violet">{t('Test mode')}</span>}
          </span>
          {p.state === 'held' && p.held_text && <span className="pay-reason small">{p.held_text}</span>}
        </span>
        <ChevronLeft className="pay-chev flip-ltr" aria-hidden />
      </button>
    </li>
  )
}
