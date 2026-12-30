import { useEffect, useState } from 'react'
import { useT } from '../i18n'
import { fromLocalInput, toLocalInput } from '../lib/format'
import { Chip, DateTimeField, Field, Notice, Switch } from '../ui'
import type { Discount, DiscountApi } from './api'
import { body, emptyDraft, fromDiscount, type Draft } from './draft'
import { MoneyField, NumberField } from './fields'
import { useSubmit } from './hooks'
import { Modal } from './Modal'
import type { MoneyConfig } from './money'

type Props = { api: DiscountApi; money: MoneyConfig; open: boolean; code: Discount | null; onClose: () => void; onSaved: (d: Discount) => void }

export function DiscountForm({ api, money, open, code, onClose, onSaved }: Props) {
  const { t } = useT()
  const f = useSubmit()
  const [d, setD] = useState<Draft>(() => emptyDraft(money.defaultCurrency))
  const patch = (p: Partial<Draft>) => setD((x) => ({ ...x, ...p }))
  useEffect(() => {
    if (!open) return
    f.clear()
    setD(code ? fromDiscount(code, toLocalInput(code.expires_at), money.defaultCurrency) : emptyDraft(money.defaultCurrency))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, code])
  const submit = () => f.run(async () => onSaved(await api.save(code?.id ?? null, body(d, fromLocalInput(d.expires)))))
  return (
    <Modal open={open} title={code ? t('Edit code') : t('New discount code')} submitLabel={code ? t('Save') : t('Add')} busy={f.busy} onSubmit={() => void submit()} onClose={onClose}>
      <Field label={t('Code')} hint={t('2 to 32 English letters, digits, - or _.')}>
        <input className="ltr" value={d.code} maxLength={32} required onChange={(e) => patch({ code: e.target.value.toUpperCase() })} {...f.bad('code')} />
      </Field>
      <div className="chips" role="group" aria-label={t('Kind of discount')}>
        <Chip pressed={d.kind === 'percent'} onClick={() => patch({ kind: 'percent' })}>{t('Percent')}</Chip>
        <Chip pressed={d.kind === 'amount'} onClick={() => patch({ kind: 'amount' })}>{t('Fixed amount')}</Chip>
      </div>
      {d.kind === 'percent' ? (
        <NumberField label={t('Percent off (1 to 100)')} value={d.percent} onChange={(percent) => patch({ percent })} invalid={f.bad('percent')} />
      ) : (
        <MoneyField money={money} label={t('Amount off')} value={d.amount} onChange={(amount) => patch({ amount })} currency={d.currency} invalid={f.bad('amount_minor')} />
      )}
      <div className="two-fields">
        <NumberField label={t('Uses in total')} hint={t('0 means no limit.')} value={d.maxUses} onChange={(maxUses) => patch({ maxUses })} />
        <NumberField label={t('Uses per person')} hint={t('0 means no limit.')} value={d.perUser} onChange={(perUser) => patch({ perUser })} />
      </div>
      <div className="two-fields">
        <MoneyField money={money} label={t('Smallest order')} value={d.minOrder} onChange={(minOrder) => patch({ minOrder })} currency={d.currency} />
        <CurrencyField money={money} value={d.currency} onChange={(currency) => patch(money.currencies ? { currency, amount: 0, minOrder: 0 } : { currency })} invalid={f.bad('currency')} />
      </div>
      <DateTimeField label={t('Expires')} value={d.expires} onChange={(expires) => patch({ expires })} emptyText={t('Never')} />
      <Switch label={t('Customers can use it')} checked={d.enabled} onChange={(enabled) => patch({ enabled })} />
      {f.error && <Notice kind="error">{t(f.error)}</Notice>}
    </Modal>
  )
}

function CurrencyField({ money, value, onChange, invalid }: { money: MoneyConfig; value: string; onChange: (v: string) => void; invalid: { 'aria-invalid'?: true } }) {
  const { t } = useT()
  return (
    <Field label={t('Currency')} hint={money.currencies ? undefined : t('IRT is Toman.')}>
      {money.currencies ? (
        <select value={value} onChange={(e) => onChange(e.target.value)} {...invalid}>
          {money.currencies.map((c) => (
            <option key={c} value={c}>
              {c === 'IRT' ? t('Toman') : c === 'XTR' ? t('Telegram Stars') : c}
            </option>
          ))}
        </select>
      ) : (
        <input className="ltr" value={value} maxLength={5} onChange={(e) => onChange(e.target.value.toUpperCase())} {...invalid} />
      )}
    </Field>
  )
}
