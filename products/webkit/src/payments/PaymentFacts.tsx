import type { ReactNode } from 'react'
import { useT } from '../i18n'
import { when } from '../lib'
import { CopyButton } from '../ui'
import type { Payment } from './api'
import { amount } from './money'
import { StatePill } from './StatePill'

export function PaymentFacts({ payment: p }: { payment: Payment }) {
  const { t } = useT()
  const different = p.asked !== p.price || p.asked_currency !== p.currency
  return (
    <>
      <div className="pay-state">
        <StatePill state={p.state} />
        {p.test && <span className="pill violet">{t('Test mode')}</span>}
        {p.late && <span className="pill info">{t('Order had closed: money is in the wallet')}</span>}
        {p.lapsed && <span className="pill warn">{t('Arrived after it was closed')}</span>}
      </div>
      <dl className="pay-facts">
        <Fact label={t('Order price')}>{amount(p.price, p.currency, t)}</Fact>
        {different && <Fact label={t('Customer was asked to send')}>{amount(p.asked, p.asked_currency, t)}</Fact>}
        <Fact label={t('For')}>{p.title || '—'}</Fact>
        <Fact label={t('Method')}>{p.kind_label}</Fact>
        <Fact label={t('Customer')}>
          <span className="ltr num">{p.user_id}</span>
        </Fact>
        {p.card && (
          <Fact label={t('Card')}>
            <span className="ltr">{p.card.number}</span> {p.card.holder}
          </Fact>
        )}
        {p.reference && !p.reference.startsWith('photo:') && (
          <Fact label={t('Reference')}>
            <span className="ltr pay-ref">{p.reference}</span>
          </Fact>
        )}
        <Fact label={t('Started')}>{when(p.created_at)}</Fact>
        {p.decided_at && <Fact label={t('Decided')}>{when(p.decided_at)}</Fact>}
      </dl>
      <CopyButton className="ghost sm" label={t('Copy the tracking code')} text={p.code} />
    </>
  )
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  )
}
