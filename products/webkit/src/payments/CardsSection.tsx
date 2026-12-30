// The cards of card to card: several, each with a daily cap, on or off.
import { useState } from 'react'
import { CreditCard, Plus } from 'lucide-react'
import { useT } from '../i18n'
import { Confirm, Empty, useToast } from '../ui'
import type { Card, PayApi } from './api'
import { CardDialog } from './CardDialog'
import { CardRow } from './CardRow'
import { payError } from './errors'
import { moved } from './move'
import { useSortable } from './Sortable'

const MAX_CARDS = 20

type Props = { api: PayApi; cards: Card[]; exists: boolean; canManage: boolean; currency: string; refresh: () => Promise<void> }

export function CardsSection({ api, cards, exists, canManage, currency, refresh }: Props) {
  const { t } = useT()
  const toast = useToast()
  const [editing, setEditing] = useState<Card | 'new' | null>(null)
  const [removing, setRemoving] = useState<Card | null>(null)
  const [busy, setBusy] = useState(false)
  const [local, setLocal] = useState<Card[] | null>(null)
  const list = local ?? cards
  const run = (work: () => Promise<unknown>) => {
    setBusy(true)
    void work()
      .catch((e) => toast('error', payError(e, t, 'settings')))
      .then(() => refresh().catch(() => undefined))
      .finally(() => {
        setLocal(null)
        setBusy(false)
      })
  }
  const move = (from: number, to: number) => {
    const next = moved(list, from, to)
    if (next === list) return
    setLocal(next)
    run(() => api.orderCards(next.map((c) => c.id)))
  }
  const drag = useSortable(move)
  const add = (
    <button type="button" disabled={!exists || list.length >= MAX_CARDS} onClick={() => setEditing('new')}>
      <Plus aria-hidden /> {t('Add a card')}
    </button>
  )
  return (
    <section className="card pay-cards">
      <div className="card-head">
        <div>
          <h2>
            <CreditCard aria-hidden /> {t('Cards')}
          </h2>
          <p className="lead">{t('Each payment gets one card that still has room today, chosen at random.')}</p>
        </div>
        {canManage && list.length > 0 && add}
      </div>
      {!exists && canManage && <p className="muted small">{t('Save the settings first, then add cards.')}</p>}
      {list.length === 0 ? (
        <Empty title={t('No card yet')} icon={CreditCard}>
          <p>{t('Without a card this method cannot be offered.')}</p>
          {canManage && add}
        </Empty>
      ) : (
        <ul className="pay-list">
          {list.map((c, i) => (
            <CardRow
              key={c.id}
              card={c}
              index={i}
              count={list.length}
              drag={drag(i)}
              onMove={move}
              currency={currency}
              canManage={canManage}
              busy={busy}
              onToggle={(on) => run(() => api.saveCard(c.id, { number: '', holder: c.holder, bank: c.bank, daily_cap: c.daily_cap, enabled: on }))}
              onEdit={() => setEditing(c)}
              onRemove={() => setRemoving(c)}
            />
          ))}
        </ul>
      )}
      {editing !== null && (
        <CardDialog
          api={api}
          card={editing === 'new' ? undefined : editing}
          currency={currency}
          onClose={() => setEditing(null)}
          onDone={() => {
            setEditing(null)
            void refresh()
          }}
        />
      )}
      <Confirm
        open={removing !== null}
        title={t('Remove this card?')}
        body={removing?.shown ? t('Customers have seen this card, so it stays in your records and is only switched off.') : t('No customer has seen it yet, so it is deleted.')}
        confirmLabel={t('Remove the card')}
        onClose={() => setRemoving(null)}
        onConfirm={() => {
          const c = removing
          setRemoving(null)
          if (c) run(() => api.removeCard(c.id))
        }}
      />
    </section>
  )
}
