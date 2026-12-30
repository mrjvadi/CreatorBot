// Add or change one card.
import { useState } from 'react'
import { digits } from '../discount/money'
import { Modal } from '../discount/Modal'
import { useT } from '../i18n'
import { Notice } from '../ui'
import type { Card, PayApi } from './api'
import { grouped, luhn } from './card'
import { payError } from './errors'
import { FieldInput } from './FieldInput'
import { parseAmount, showAmount, unitOf } from './money'

type Props = { api: PayApi; card?: Card; currency: string; onClose: () => void; onDone: () => void }

export function CardDialog({ api, card, currency, onClose, onDone }: Props) {
  const { t } = useT()
  const [number, setNumber] = useState('')
  const [holder, setHolder] = useState(card?.holder ?? '')
  const [bank, setBank] = useState(card?.bank ?? '')
  const [cap, setCap] = useState(showAmount(card?.daily_cap ?? 0, currency))
  const [numberError, setNumberError] = useState('')
  const [failure, setFailure] = useState('')
  const [busy, setBusy] = useState(false)
  async function submit() {
    setFailure('')
    if ((!card || number) && !luhn(number)) {
      setNumberError(t('This card number is not right. Check the 16 digits.'))
      return
    }
    setBusy(true)
    const body = { number: digits(number), holder: holder.trim(), bank: bank.trim(), daily_cap: parseAmount(cap, currency), enabled: card?.enabled ?? true }
    try {
      await (card ? api.saveCard(card.id, body) : api.addCard(body))
      onDone()
    } catch (e) {
      setFailure(payError(e, t, 'settings'))
      setBusy(false)
    }
  }
  return (
    <Modal open title={card ? t('Edit card') : t('Add a card')} submitLabel={t('Save')} busy={busy} onSubmit={() => void submit()} onClose={onClose}>
      <FieldInput label={t('The card’s number')} required={!card} error={numberError} hint={card ? t('Now {number}. Leave empty to keep it.', { number: card.number }) : undefined}>
        {(a11y) => (
          <input
            {...a11y}
            dir="ltr"
            inputMode="numeric"
            autoComplete="off"
            disabled={card?.shown}
            value={grouped(number)}
            onChange={(e) => {
              setNumber(digits(e.target.value).slice(0, 16))
              setNumberError('')
            }}
          />
        )}
      </FieldInput>
      {card?.shown && <p className="hint">{t('A card that customers have seen keeps its number. Switch it off and add the new one.')}</p>}
      <FieldInput label={t('Card holder')}>{(a11y) => <input {...a11y} maxLength={64} value={holder} onChange={(e) => setHolder(e.target.value)} />}</FieldInput>
      <FieldInput label={t('Bank')}>{(a11y) => <input {...a11y} maxLength={64} value={bank} onChange={(e) => setBank(e.target.value)} />}</FieldInput>
      <FieldInput label={t('Most this card takes in a day ({unit})', { unit: unitOf(currency, t) })} hint={t('Empty means no limit.')}>
        {(a11y) => <input {...a11y} dir="ltr" inputMode="numeric" value={cap} onChange={(e) => setCap(digits(e.target.value))} />}
      </FieldInput>
      {failure && <Notice kind="error">{failure}</Notice>}
    </Modal>
  )
}
