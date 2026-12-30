import { Pencil, Trash2 } from 'lucide-react'
import { useT } from '../i18n'
import { Progress } from '../chart'
import { Switch } from '../ui'
import type { Card } from './api'
import { amount } from './money'
import { SortableRow, type Drag } from './Sortable'

type Props = {
  card: Card
  index: number
  count: number
  drag: Drag
  onMove: (from: number, to: number) => void
  currency: string
  canManage: boolean
  busy: boolean
  onToggle: (on: boolean) => void
  onEdit: () => void
  onRemove: () => void
}

export function CardRow({ card, index, count, drag, onMove, currency, canManage, busy, onToggle, onEdit, onRemove }: Props) {
  const { t } = useT()
  const name = card.holder || card.number
  const full = card.daily_cap > 0 && card.used_today >= card.daily_cap
  return (
    <SortableRow drag={drag} index={index} count={count} name={name} onMove={onMove} disabled={!canManage || busy || count < 2}>
      <div className="pay-main">
        <strong className="ltr pay-number">{card.number}</strong>
        <span className="muted small">{[card.holder, card.bank].filter(Boolean).join(' · ') || t('No name')}</span>
        <span className="small num">
          {card.daily_cap > 0
            ? t('Today {used} of {cap}', { used: amount(card.used_today, currency, t), cap: amount(card.daily_cap, currency, t) })
            : t('Today {used}, no daily cap', { used: amount(card.used_today, currency, t) })}
        </span>
        {card.daily_cap > 0 && <Progress value={card.used_today} max={card.daily_cap} tone={full ? 'warn' : 'ok'} ariaLabel={t('Used today')} size="sm" />}
        <span className="pay-state">
          {full && <span className="pill warn">{t('Full for today')}</span>}
          {!card.enabled && <span className="pill">{t('Off for customers')}</span>}
        </span>
      </div>
      <Switch compact ariaLabel={t('Card {name} is on', { name })} checked={card.enabled} disabled={!canManage || busy} onChange={onToggle} />
      {canManage && (
        <span className="pay-open row-actions">
          <button type="button" className="secondary sm" onClick={onEdit}>
            <Pencil aria-hidden /> {t('Edit')}
          </button>
          <button type="button" className="danger sm" onClick={onRemove}>
            <Trash2 aria-hidden /> {t('Delete it')}
          </button>
        </span>
      )}
    </SortableRow>
  )
}
