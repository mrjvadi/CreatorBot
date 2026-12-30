// Saying which card payment a deposit paid: pick one that fits, or type its
// tracking code. Attaching approves the payment.
import { useState } from 'react'
import { Modal } from '../discount/Modal'
import { useT } from '../i18n'
import { useLoad } from '../lib'
import { Notice, Skeleton, useToast } from '../ui'
import type { Deposit, PayApi } from './api'
import { candidates } from './candidates'
import { payError } from './errors'
import { FieldInput } from './FieldInput'
import { amount } from './money'

export function AttachDialog({ api, deposit, onClose, onDone }: { api: PayApi; deposit: Deposit; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const [code, setCode] = useState('')
  const [failure, setFailure] = useState('')
  const [busy, setBusy] = useState(false)
  const [list] = useLoad(async () => {
    const pages = await Promise.all(['held', 'review', 'waiting'].map((tab) => api.payments({ tab, kind: 'card' })))
    return candidates(deposit.amount_rial, pages.flat())
  }, [deposit.id])
  async function submit() {
    setBusy(true)
    setFailure('')
    try {
      await api.attach(deposit.id, code.trim())
      toast('ok', t('The payment was approved.'))
      onDone()
    } catch (e) {
      setFailure(payError(e, t, 'deposit'))
      setBusy(false)
    }
  }
  return (
    <Modal open title={t('Attach to a payment')} submitLabel={t('Attach and approve')} busy={busy} disabled={!code.trim()} onSubmit={() => void submit()} onClose={onClose}>
      <p>{t('Deposit of {amount}. The payment you choose is approved and its order delivered; this cannot be undone.', { amount: amount(Math.round(deposit.amount_rial / 10), 'IRT', t) })}</p>
      {list.state === 'loading' && <Skeleton rows={2} />}
      {list.state === 'ok' && list.data.length > 0 && (
        <fieldset className="pay-group">
          <legend>{t('Payments this money covers')}</legend>
          {list.data.map((p) => (
            <label key={p.id} className="pay-choice">
              <input type="radio" name="payment" checked={code === p.code} onChange={() => setCode(p.code)} />
              <span className="grow">
                <span className="num">{amount(p.asked, p.asked_currency, t)}</span>
                <span className="muted small">
                  <span className="ltr">{p.code}</span> · {p.title} · <span className="ltr">{p.user_id}</span>
                </span>
              </span>
            </label>
          ))}
        </fieldset>
      )}
      <FieldInput label={t('Or type the tracking code')}>
        {(a11y) => (
          <input
            {...a11y}
            dir="ltr"
            autoComplete="off"
            value={code}
            onChange={(e) => {
              setCode(e.target.value)
              setFailure('')
            }}
          />
        )}
      </FieldInput>
      {failure && <Notice kind="error">{failure}</Notice>}
    </Modal>
  )
}
