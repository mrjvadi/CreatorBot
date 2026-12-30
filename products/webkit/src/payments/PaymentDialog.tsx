// One payment: what it is, its receipt, what happened, and the decision.
import { useState, type ReactNode } from 'react'
import { Check, Loader2, RefreshCw, X } from 'lucide-react'
import { Modal } from '../discount/Modal'
import { useT } from '../i18n'
import { useLoad } from '../lib'
import { Confirm, Notice, Skeleton, useToast } from '../ui'
import type { Detail, Payment, PayApi } from './api'
import { payError } from './errors'
import { History } from './History'
import { amount } from './money'
import { PaymentFacts } from './PaymentFacts'
import { Receipt } from './Receipt'

type Props = {
  api: PayApi
  id: number
  code: string
  canReview: boolean
  online: boolean
  receiptSrc?: (payment: Payment) => string
  extra?: PaymentExtra
  onChanged: (p: Payment) => void
  onClose: () => void
}

type Action = 'approve' | 'reject' | 'ask'

/** A product's own actions on a payment (a refund); changed() reads it again. */
export type PaymentExtra = (payment: Payment, changed: () => void) => ReactNode

export function PaymentDialog({ api, id, code, canReview, online, receiptSrc, extra, onChanged, onClose }: Props) {
  const { t } = useT()
  const toast = useToast()
  const [detail, reload, set] = useLoad<Detail>(() => api.payment(id), [id])
  const [asking, setAsking] = useState<'approve' | 'reject' | null>(null)
  const [busy, setBusy] = useState<Action | ''>('')
  const [failure, setFailure] = useState('')
  async function decide(action: Action) {
    setBusy(action)
    setFailure('')
    try {
      const d = await api.decide(id, action)
      set(d)
      onChanged(d.payment)
      if (action !== 'ask') toast('ok', d.changed ? t('Done') : t('It had already been decided.'))
    } catch (e) {
      setFailure(payError(e, t, 'payment'))
    } finally {
      setBusy('')
    }
  }
  const p = detail.state === 'ok' ? detail.data.payment : undefined
  return (
    <>
      <Modal open wide title={t('Payment {code}', { code })} onClose={onClose}>
        {detail.state === 'loading' && <Skeleton rows={4} />}
        {detail.state === 'error' && (
          <Notice kind="error" retry={reload}>
            {t(detail.error)}
          </Notice>
        )}
        {p && detail.state === 'ok' && (
          <div className="page-stack">
            <PaymentFacts payment={p} />
            {p.state === 'held' && (
              <Notice kind="warn">
                <strong>{p.held_text || t('Something does not match.')}</strong> {p.money_in ? t('Money has arrived.') : ''} {t('The customer was told not to pay again.')}
              </Notice>
            )}
            <Receipt payment={p} src={p.receipt_file_id ? receiptSrc?.(p) : undefined} />
            <History events={detail.data.events} payer={p.user_id} />
            <Actions payment={p} canReview={canReview} online={online} busy={busy} ask={setAsking} check={() => void decide('ask')} />
            {extra?.(p, () => {
              void api.payment(id).then((d) => {
                set(d)
                onChanged(d.payment)
              })
            })}
            {failure && <Notice kind="error">{failure}</Notice>}
          </div>
        )}
      </Modal>
      <Confirm
        open={asking !== null}
        plain={asking === 'approve'}
        title={asking === 'approve' ? t('Approve this payment?') : t('Reject this payment?')}
        body={
          p &&
          (asking === 'approve'
            ? t('{amount} counts as paid and the order is delivered. Check that the money is in your account. This cannot be undone.', { amount: amount(p.price, p.currency, t) })
            : t('The customer is told it was rejected. If money did arrive, give it back yourself.'))
        }
        confirmLabel={asking === 'approve' ? t('Yes, approve') : t('Yes, reject')}
        onClose={() => setAsking(null)}
        onConfirm={() => {
          const a = asking
          setAsking(null)
          if (a) void decide(a)
        }}
      />
    </>
  )
}

type ActionsProps = { payment: Payment; canReview: boolean; online: boolean; busy: Action | ''; ask: (a: 'approve' | 'reject') => void; check: () => void }

function Actions({ payment: p, canReview, online, busy, ask, check }: ActionsProps) {
  const { t } = useT()
  const canApprove = p.state === 'review' || p.state === 'held'
  const canReject = canApprove || p.state === 'open'
  const canAsk = online && p.state !== 'paid' && p.state !== 'refunded'
  if (!canReject && !canAsk) return null
  if (!canReview) return <Notice kind="info">{t('Only an admin who may review payments can decide this.')}</Notice>
  const spin = (a: Action) => busy === a && <Loader2 className="spin" aria-hidden />
  return (
    <div className="pay-actions">
      {canApprove && (
        <button type="button" disabled={busy !== ''} onClick={() => ask('approve')}>
          {spin('approve') || <Check aria-hidden />} {t('Approve')}
        </button>
      )}
      {canReject && (
        <button type="button" className="danger outline" disabled={busy !== ''} onClick={() => ask('reject')}>
          {spin('reject') || <X aria-hidden />} {t('Reject')}
        </button>
      )}
      {canAsk && (
        <button type="button" className="secondary" disabled={busy !== ''} onClick={check}>
          {spin('ask') || <RefreshCw aria-hidden />} {t('Ask the gateway now')}
        </button>
      )}
    </div>
  )
}
