import { Pencil, Trash2 } from 'lucide-react'
import { useT } from '../i18n'
import { n, when } from '../lib/format'
import { Switch } from '../ui'
import type { Discount } from './api'
import { discountState } from './draft'
import type { MoneyConfig } from './money'

type Props = { d: Discount; money: MoneyConfig; busy: boolean; onToggle: (d: Discount, v: boolean) => void; onEdit: (d: Discount) => void; onDelete: (d: Discount) => void }

export function DiscountRow({ d, money, busy, onToggle, onEdit, onDelete }: Props) {
  const { t } = useT()
  const state = discountState(d)
  return (
    <div className="list-item">
      <div className="grow">
        <div className="title">
          <bdi dir="ltr" className="code">{d.code}</bdi> <span className={'pill ' + state.tone}>{t(state.label)}</span>
        </div>
        <div className="meta">
          <b>{d.percent ? t('{n}% off', { n: n(d.percent) }) : t('{amount} off', { amount: money.format(d.amount_minor, d.currency, t) })}</b>
          <span>{d.max_uses ? t('Used {used} of {max}', { used: n(d.used), max: n(d.max_uses) }) : t('Used {used} times', { used: n(d.used) })}</span>
          {d.min_order_minor > 0 && <span>{t('Orders from {amount}', { amount: money.format(d.min_order_minor, d.currency, t) })}</span>}
          {d.expires_at && <span>{t('Until {when}', { when: when(d.expires_at) })}</span>}
        </div>
      </div>
      <div className="row-actions">
        <Switch compact ariaLabel={t('Code {code} is on', { code: d.code })} checked={d.enabled} disabled={busy} onChange={(v) => onToggle(d, v)} />
        <button type="button" className="ghost icon" aria-label={t('Edit')} title={t('Edit')} onClick={() => onEdit(d)}><Pencil /></button>
        <button type="button" className="danger icon" aria-label={t('Delete')} title={t('Delete')} disabled={d.used > 0} onClick={() => onDelete(d)}><Trash2 /></button>
      </div>
    </div>
  )
}
