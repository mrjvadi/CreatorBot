import { useCallback, useMemo } from 'react'
import { Gift, Undo2 } from 'lucide-react'
import type { Call } from '../api'
import { NumberField } from '../discount/fields'
import type { MoneyConfig } from '../discount/money'
import '../discount/sales.css'
import { useT } from '../i18n'
import { n } from '../lib/format'
import { Empty, Notice, Skeleton, StatTile, Switch } from '../ui'
import { createReferralApi, type Inviter, type Money, type ReferralApi } from './api'
import { Card, Loading, OfferState, SaveBar } from './parts'
import { useForm } from './useForm'
import { useInviters } from './useInviters'

type Props = {
  call: Call
  money: MoneyConfig
  /** Whether this admin may see who was paid what. */
  totals: boolean
  /** A link to a user's page, when the product has one. */
  userPath?: (id: number) => string
  /** What the inviter gets, in the product's words. */
  lead: string
}

export function ReferralPanel({ call, money, totals, userPath, lead }: Props) {
  const { t } = useT()
  const api = useMemo(() => createReferralApi(call), [call])
  const load = useCallback(() => api.get(), [api])
  const f = useForm(load, ({ active: _, ...v }) => api.save(v))
  const d = f.draft
  if (!d) return <Loading state={f.data.state} error={f.data.state === 'error' ? f.data.error : ''} retry={f.reload} />
  return (
    <div className={'page-stack sales-kit' + (f.dirty ? ' has-sticky' : '')}>
      <Card title={t('Referral')} lead={t(lead)} aside={<OfferState active={!!f.stored?.active} enabled={!!f.stored?.enabled} />}>
        <Switch label={t('Reward invitations')} checked={d.enabled} onChange={(enabled) => f.patch({ enabled })} />
        <NumberField label={t('Share of each payment (percent)')} hint={t('Between 0 and 50.')} value={d.percent} onChange={(percent) => f.patch({ percent })} invalid={f.submit.bad('referral_percent')} />
      </Card>
      {totals ? <Inviters api={api} money={money} userPath={userPath} /> : <Notice kind="info">{t('Totals are shown to admins who manage payments.')}</Notice>}
      <SaveBar dirty={f.dirty} busy={f.submit.busy} onSave={() => void f.save()} onReset={f.reset} error={f.submit.error} />
    </div>
  )
}

function Lines({ m, money }: { m: Money | null; money: MoneyConfig }) {
  const { t } = useT()
  const list = Object.entries(m ?? {}).sort((a, b) => b[1] - a[1])
  if (list.length === 0) return <>—</>
  return <>{list.map(([cur, v]) => <span key={cur} className="money-line">{money.format(v, cur, t)}</span>)}</>
}

function InviterRow({ i, money, userPath }: { i: Inviter; money: MoneyConfig; userPath?: (id: number) => string }) {
  const { t } = useT()
  // an isolate keeps the «@» on the left inside right-to-left text
  const name = i.username ? `\u2066@${i.username}\u2069` : String(i.inviter_id)
  const inner = (
    <>
      <div className="grow">
        <div className="title">{name}</div>
        <div className="meta"><span>{t('{n} people invited', { n: n(i.invited) })}</span></div>
      </div>
      <div className="row-end"><b><Lines m={i.earned} money={money} /></b></div>
    </>
  )
  return userPath ? <a className="list-item" href={'#' + userPath(i.inviter_id)}>{inner}</a> : <div className="list-item">{inner}</div>
}

function Inviters({ api, money, userPath }: { api: ReferralApi; money: MoneyConfig; userPath?: (id: number) => string }) {
  const { t } = useT()
  const v = useInviters(api)
  if (v.error && !v.totals) return <Notice kind="error" retry={v.reload}>{t(v.error)}</Notice>
  if (!v.totals) return <Skeleton rows={3} />
  return (
    <>
      <div className="tiles">
        <StatTile icon={Gift} label={t('Rewards paid')} value={<Lines m={v.totals.paid} money={money} />} />
        <StatTile icon={Undo2} label={t('Rewards taken back')} value={<Lines m={v.totals.reversed} money={money} />} />
      </div>
      <section className="card pad-0">
        <div className="card-head pad"><h2>{t('Inviters')}</h2></div>
        {v.items.length === 0 ? <Empty title={t('Nobody has invited anyone yet')} /> : (
          <div className="list">{v.items.map((i) => <InviterRow key={i.inviter_id} i={i} money={money} userPath={userPath} />)}</div>
        )}
      </section>
      {v.error && <Notice kind="error" retry={v.reload}>{t(v.error)}</Notice>}
      {v.more && (
        <div className="load-more">
          <button type="button" className="secondary" disabled={v.loading} onClick={v.loadMore}>{t('Show more')}</button>
        </div>
      )}
    </>
  )
}
