import { useState, type FormEvent } from 'react'
import { can } from '../../../access'
import { financeApi, type LedgerTx, type RefundState } from '../../../financeApi'
import { useMe } from '../../../App'
import { useT } from '../../../i18n'
import { newIntent } from '../../../api'
import { amount, toMinor } from '../../../lib'
import { Button, DateText, Field, MoneyText, Textarea, TextInput, useErrorText, useToast } from '../../../ui'

// What was paid back of a transaction and, for a person who may, the form to
// pay back more. The wallet decides what is allowed; this only asks.
export function Refunds({ tx, onDone }: { tx: LedgerTx; onDone: () => void }) {
  const { t } = useT()
  const me = useMe()
  const r = tx.refund
  if (!r) return null
  if (!r.refundable) return <p className="muted small">{t('This transaction cannot be refunded.')}</p>
  const why = r.cap.minor <= 0 ? 'Refunds are turned off: no cap is set on the wallet.' : r.available.minor <= 0 ? 'Nothing is left to refund.' : ''
  return (
    <section className="fin-refunds" aria-label={t('Refunds')}>
      <h3>{t('Refunds')}</h3>
      <dl>
        <div><dt>{t('Refunded so far')}</dt><dd><MoneyText minor={r.refunded.minor} asset="TON" /></dd></div>
        <div><dt>{t('Can be refunded now')}</dt><dd><MoneyText minor={r.available.minor} asset="TON" /></dd></div>
      </dl>
      {r.items.length > 0 && (
        <ul>
          {r.items.map((x) => (
            <li key={x.transaction_id}>
              <strong>{t('Refunded {amount} TON', { amount: amount(x.amount.minor) })}</strong>
              <span>{x.reason}</span>
              <span className="muted small">{t('by user {id}', { id: x.actor.replace(/^user:/, '') })} · <DateText iso={x.at} style="datetime" /></span>
            </li>
          ))}
        </ul>
      )}
      {can(me, 'refund') && (why ? <p className="muted small">{t(why)}</p> : <RefundForm id={tx.transaction_id} state={r} onDone={onDone} />)}
    </section>
  )
}

function RefundForm({ id, state, onDone }: { id: string; state: RefundState; onDone: () => void }) {
  const { t } = useT()
  const errorText = useErrorText()
  const toast = useToast()
  const [value, setValue] = useState('')
  const [reason, setReason] = useState('')
  // The key is made when the refund is reviewed, so pressing «yes» again after
  // a lost answer repeats the same refund instead of adding one.
  const [key, setKey] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const minor = toMinor(value)
  const valid = minor !== null && minor <= state.available.minor && reason.trim() !== ''
  const edit = (set: (v: string) => void) => (e: { target: { value: string } }) => {
    set(e.target.value)
    setKey('')
    setError('')
  }

  const review = (e: FormEvent) => {
    e.preventDefault()
    if (valid) setKey(newIntent())
  }
  async function send() {
    setBusy(true)
    setError('')
    try {
      await financeApi.refund(id, { amount_ton: value.trim(), reason: reason.trim(), key })
      toast('ok', t('Refunded.'))
      setValue('')
      setReason('')
      setKey('')
      onDone()
    } catch (err) {
      const lost = !(err instanceof Error) || !('status' in err) || (err as { status: number }).status >= 500
      setError(lost ? t('No answer came. Pressing again is safe: the same request is not paid twice.') : errorText(err.message))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="stack" onSubmit={review}>
      <Field label={t('Refund amount (TON)')} required>
        <TextInput ltr inputMode="decimal" value={value} onChange={edit(setValue)} />
      </Field>
      <Field label={t('Reason (kept for good)')} required>
        <Textarea rows={2} maxLength={500} value={reason} onChange={edit(setReason)} />
      </Field>
      {key ? (
        <div className="fin-confirm" role="alert">
          <p>{t('Pay {amount} TON back to the payer?', { amount: amount(minor ?? 0) })}</p>
          <p><strong>{t('The purchase stays active: it is not cancelled. Only money moves, and the payer is told.')}</strong></p>
          <div className="fin-filter-actions">
            <Button size="sm" variant="danger" loading={busy} onClick={send}>{t('Yes, refund')}</Button>
            <Button size="sm" variant="secondary" disabled={busy} onClick={() => setKey('')}>{t('Cancel')}</Button>
          </div>
        </div>
      ) : (
        <div><Button type="submit" size="sm" variant="secondary" disabled={!valid}>{t('Review the refund')}</Button></div>
      )}
      {error && <p className="fin-error" role="alert">{error}</p>}
    </form>
  )
}
