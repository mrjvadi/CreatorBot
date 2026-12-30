import { useState } from 'react'
import { ChevronDown, Coins, Info } from 'lucide-react'
import { api, type Settlement } from '../api'
import { useT } from '../i18n'
import { moneyPlain, n, useLoad, useMedia } from '../lib'
import { Button, DataTable, DateText, MoneyText, StatusChip } from '../ui'

// What a bot earns from the buttons the platform places on it. Optional: if
// the ads service is down this is one quiet row, never an alarm.

export function EarningsCard({ id, free }: { id: string; free: boolean }) {
  const { t } = useT()
  const [a, reload] = useLoad(() => Promise.all([api.ads.instance(id), api.ads.categories(), api.ads.settlements(id)]), [id])
  const wide = useMedia('(min-width: 960px)')
  const [open, setOpen] = useState(false)
  const expanded = wide || open

  if (a.state === 'loading')
    return (
      <section className="card earn" aria-busy="true">
        <div className="skeleton" style={{ height: 20, width: '40%' }} />
        <div className="skeleton" style={{ height: 36, width: '60%', marginTop: 12 }} />
      </section>
    )
  if (a.state === 'error')
    return (
      <section className="card earn earn-down">
        <h2>
          <Coins aria-hidden /> {t('Earnings from platform buttons')}
        </h2>
        <p className="muted">
          {t('Earnings are not available right now.')}{' '}
          <Button variant="ghost" size="sm" onClick={reload}>
            {t('Try again')}
          </Button>
        </p>
      </section>
    )
  const [inst, cats, settlements] = a.data
  const asset = inst.earned_total.asset || inst.accrued.asset || 'TON'
  const cat = cats.items.find((c) => c.id === inst.category)
  return (
    <section className="card earn">
      {wide ? (
        <h2>
          <Coins aria-hidden /> {t('Earnings from platform buttons')}
        </h2>
      ) : (
        <button type="button" className="earn-toggle" aria-expanded={open} onClick={() => setOpen(!open)}>
          <span className="earn-toggle-t">
            <Coins aria-hidden /> {t('Earnings from platform buttons')}
          </span>
          <span className="earn-sum">
            {t('Settled')} <MoneyText minor={inst.earned_total.minor} asset={asset} /> · {t('Pending')} <MoneyText minor={inst.accrued.minor} asset={asset} />
          </span>
          <ChevronDown aria-hidden className="earn-chev" />
        </button>
      )}
      {expanded && (
        <div className="earn-body">
          <div className="earn-head">
            <div>
              <div className="earn-big">
                <MoneyText minor={inst.earned_total.minor} asset={asset} />
              </div>
              <div className="muted small">{t('Settled so far')}</div>
            </div>
            <div className="earn-side">
              <span title={t('Paid in the next daily settlement.')}>
                <StatusChip tone="neutral" icon={Info}>
                  <MoneyText minor={inst.accrued.minor} asset={asset} /> {t('pending')}
                </StatusChip>
              </span>
              <span className="muted small">{t('{joined} joined · {inside} still in the channel', { joined: n(inst.joined), inside: n(inst.inside) })}</span>
            </div>
          </div>
          <p className="earn-how">{t('You are paid every day for each person your bot sends to a sponsor’s channel.')}</p>
          <details className="earn-more">
            <summary>{t('Details')}</summary>
            <p>{t('The longer a member stays (up to seven days), the more you earn. The platform fee is taken from each payout.')}</p>
            {free && <p>{t('On the free plan you receive {share}% of it; the rest is the platform’s share for the bot.', { share: n(inst.share_bps / 100) })}</p>}
            {cat && (
              <p>
                {t('Bot category: {title} — each member is worth {rate}% of the sponsor’s price.', { title: cat.title, rate: n(inst.rate_bps / 100) })} {cat.description}
              </p>
            )}
            <p className="muted">{t('The category is set by the platform admin; ask them if it is wrong.')}</p>
          </details>
          <Payouts items={settlements.items} />
        </div>
      )}
    </section>
  )
}

function Payouts({ items }: { items: Settlement[] }) {
  const { t, tn } = useT()
  const [shown, setShown] = useState(10)
  return (
    <div className="earn-payouts">
      <h3>{t('Daily payouts')}</h3>
      <DataTable<Settlement>
        caption={t('Daily payouts')}
        rows={items.slice(0, shown)}
        rowKey={(s) => String(s.id)}
        empty={<p className="muted">{t('No payout yet; settlement runs automatically every day.')}</p>}
        columns={[
          { key: 'day', header: t('Day'), primary: true, cell: (s) => <DateText iso={s.day} />, nowrap: true },
          { key: 'net', header: t('Amount'), align: 'end', cell: (s) => <strong title={t('Platform fee {fee}', { fee: moneyPlain(s.fee.minor, s.fee.asset) })}><MoneyText minor={s.net.minor} asset={s.net.asset} /></strong> },
          { key: 'members', header: t('Members'), cell: (s) => tn('{n} member', '{n} members', s.members, { n: n(s.members) }), hideOnCard: false },
          { key: 'state', header: t('Status'), status: true, cell: (s) => <StatusChip tone={s.state === 'paid' ? 'ok' : 'warn'}>{s.state === 'paid' ? t('Paid') : t('Pending')}</StatusChip> },
        ]}
      />
      {items.length > shown && (
        <div className="earn-more-btn">
          <Button variant="secondary" size="sm" onClick={() => setShown(shown + 10)}>
            {t('Show more')}
          </Button>
        </div>
      )}
    </div>
  )
}

