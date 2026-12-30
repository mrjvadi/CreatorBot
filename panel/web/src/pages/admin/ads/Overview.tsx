import { useMe } from '../../../App'
import { can } from '../../../access'
import { useState } from 'react'
import { Coins, Megaphone, ShieldAlert, Tag, Users } from 'lucide-react'
import { api } from '../../../api'
import { useT } from '../../../i18n'
import { Link, money, n } from '../../../lib'
import { Button, Card, CardHeader, Confirm, MoneyText, Skeleton, Stat, useToast } from '../../../ui'
import { adsCall, useFail, useLive } from '../shared'
import { AdsLayout } from './Layout'
import { MemberPoolCard } from './MemberPool'

export function AdsOverviewPage() {
  const mayDecide = can(useMe(), 'finance_decide')
  const { t, tn } = useT()
  const toast = useToast()
  const fail = useFail()
  const s = useLive(() => adsCall(api.adminAds.stats()), [])
  const camps = useLive(() => adsCall(api.adminAds.campaigns()).catch(() => null), [])
  const [ask, setAsk] = useState(false)
  const [busy, setBusy] = useState(false)
  const lead = t('Sponsors, bot categories, pricing and daily payouts.')

  async function settle() {
    setBusy(true)
    try {
      const r = await api.adminAds.settle()
      setAsk(false)
      toast('ok', tn('{n} payout made, {h} held for review', '{n} payouts made, {h} held for review', r.settlements, { n: n(r.settlements), h: n(r.held) }))
      s.reload()
    } catch (e) {
      setAsk(false)
      fail(e)
    } finally {
      setBusy(false)
    }
  }

  if (s.loading)
    return (
      <AdsLayout lead={lead}>
        <Skeleton.Tiles count={6} />
      </AdsLayout>
    )
  if (s.error || !s.data) return <AdsLayout lead={lead} error={s.error ?? ''} onRetry={s.reload} />
  const d = s.data
  const pendingCamps = camps.data?.items.filter((c) => c.advertiser && c.state === 'pending').length ?? 0
  const acts = [
    d.held > 0 && { to: '/admin/ads/settlements?state=held', n: d.held, label: t('Payouts on hold'), icon: ShieldAlert },
    pendingCamps > 0 && { to: '/admin/ads/campaigns?filter=pending', n: pendingCamps, label: t('Campaigns waiting for approval'), icon: Megaphone },
  ].filter(Boolean) as { to: string; n: number; label: string; icon: typeof Tag }[]
  return (
    <AdsLayout lead={lead}>
      <section className="stack-sm" aria-labelledby="ad-act">
        <h2 id="ad-act" className="h-sec">{t('Needs action')}</h2>
        {acts.length === 0 ? (
          <div className="ov-ok" role="status">{t('Everything is in order')}</div>
        ) : (
          <div className="ov-actions">
            {acts.map((a) => (
              <Link key={a.to} to={a.to} className="ov-act ov-warn">
                <span className="ov-act-icon"><a.icon aria-hidden /></span>
                <span className="ov-act-n num">{n(a.n)}</span>
                <span className="ov-act-label">{a.label}</span>
              </Link>
            ))}
          </div>
        )}
      </section>
      <section className="stack-sm" aria-labelledby="ad-traffic">
        <h2 id="ad-traffic" className="h-sec">{t('Traffic')}</h2>
        <div className="ov-tiles">
          <Stat icon={Megaphone} label={t('Active sponsors')} value={n(d.campaigns)} to="/admin/ads/campaigns" />
          <Stat icon={Tag} label={t('Bot categories')} value={n(d.categories)} to="/admin/ads/categories" />
          <Stat icon={Users} label={t('Bots carrying buttons')} value={n(d.bots)} />
          <Stat icon={Users} label={t('Members inside now')} value={n(d.inside)} note={t('{n} joined today', { n: n(d.joined_today) })} />
        </div>
      </section>
      <section className="stack-sm" aria-labelledby="ad-money">
        <h2 id="ad-money" className="h-sec">{t('Money')}</h2>
        <div className="ov-tiles ov-3">
          <Stat icon={Coins} label={t('Paid to bot owners')}><MoneyText minor={d.paid_total.minor} asset={d.paid_total.asset} /></Stat>
          <Stat label={t('Platform fee earned')}><MoneyText minor={d.fee_total.minor} asset={d.fee_total.asset} /></Stat>
          <Stat label={t('Waiting to be paid')} note={t('gross, before the fee')}><MoneyText minor={d.pending_payout.minor} asset={d.pending_payout.asset} /></Stat>
        </div>
      </section>
      <MemberPoolCard />
      {mayDecide && <Card>
        <CardHeader title={t('Daily settlement')} lead={t('Runs on its own every hour and pays each bot at most once a day. Run it now to pay what has accrued so far today.')} />
        <Button variant="secondary" icon={Coins} onClick={() => setAsk(true)}>{t('Settle now')}</Button>
      </Card>}
      <Confirm
        open={ask}
        danger={false}
        busy={busy}
        title={t('Settle now?')}
        consequence={t('About {amount} (before the fee) is paid to bot owners’ wallets. Payouts of low-trust bots are held for your review.', { amount: money(d.pending_payout.minor, d.pending_payout.asset) })}
        confirmLabel={t('Settle now')}
        onConfirm={() => void settle()}
        onClose={() => setAsk(false)}
      />
    </AdsLayout>
  )
}
