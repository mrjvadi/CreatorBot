import { useState } from 'react'
import { Ban as BanIcon, Power, ShieldCheck, History } from 'lucide-react'
import { adminPublishers, type PubChatDetail, type PubUpdate } from '../../../publishersApi'
import { useT } from '../../../i18n'
import { Link, money, n, toMinor } from '../../../lib'
import { AreaChart } from '../../../chart'
import { Button, DateText, ErrorState, Field, LinkButton, MoneyText, Select, Skeleton, TextInput, useToast } from '../../../ui'
import { adsCall, useFail, useLive } from '../shared'
import { BanDialog } from './BanDialog'
import { ASSET, ChatName, ChatStateChip, KindText, LabelChip, labelOf, rateText, sourceOf, usePaged } from './pubParts'

// One chat for the operator: what it earned, how its quality moved, and the
// few things an operator may change (rate or tier, daily cap, on/off, ban).

export function ChatDetail({ id, onChanged, onClose }: { id: number; onChanged: () => void; onClose: () => void }) {
  const { t } = useT()
  const d = useLive(() => adsCall(adminPublishers.chat(id)), [id])
  if (d.loading) return <Skeleton.Form fields={4} />
  if (d.error || !d.data) return <ErrorState error={d.error ?? ''} onRetry={d.reload} />
  return <Body d={d.data} onSaved={() => { d.reload(); onChanged() }} onClose={onClose} t={t} />
}

function Body({ d, onSaved, onClose, t }: { d: PubChatDetail; onSaved: () => void; onClose: () => void; t: ReturnType<typeof useT>['t'] }) {
  const toast = useToast()
  const fail = useFail()
  const c = d.chat
  const group = c.kind === 'group'
  const tiers = useLive(() => (group ? adsCall(adminPublishers.tiers()) : Promise.resolve({ tiers: [] })), [group])
  const posts = usePaged((cursor) => adsCall(adminPublishers.audit({ by: 'chat', id: c.id, kinds: ['post'], limit: 5, cursor })), [c.id])
  const [rate, setRate] = useState(rateText(c.rate.minor))
  const [tier, setTier] = useState(c.tier ?? '')
  const [cap, setCap] = useState(String(c.daily_cap))
  const [busy, setBusy] = useState(false)
  const [ban, setBan] = useState(false)
  const rateMinor = toMinor(rate)
  const capN = Number(cap)
  const rateBad = !group && rate.trim() !== '' && rateMinor === null
  const capBad = !Number.isInteger(capN) || capN < 0 || capN > 50
  const banned = c.state === 'banned'

  async function save(u: PubUpdate, ok: string) {
    setBusy(true)
    try {
      await adsCall(adminPublishers.update(c.id, u))
      toast('ok', ok)
      onSaved()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  function submit() {
    if (rateBad || capBad) return
    const u: PubUpdate = { daily_cap: capN }
    if (group) u.tier = tier
    else if (rateMinor !== null) u.rate = { asset: ASSET, minor: rateMinor }
    void save(u, t('Saved'))
  }
  async function unban() {
    setBusy(true)
    try {
      await adsCall(adminPublishers.unban('chat', c.id))
      toast('ok', t('Ban lifted'))
      onSaved()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  const trend = (d.history ?? []).map((h) => ({ label: h.day.slice(5), value: Math.round(h.q * 100) }))
  const sourceQ = '?source=' + encodeURIComponent(sourceOf(c))

  return (
    <div className="pub-detail">
      <div className="pub-detail-head">
        <ChatName chat={c} />
        <span className="pub-chips">
          <ChatStateChip state={c.state} />
          <LabelChip label={labelOf(c.score)} />
          <span className="muted small"><KindText kind={c.kind} /> · {t('{n} members', { n: n(c.members) })}</span>
        </span>
      </div>
      <dl className="pub-facts">
        <div><dt>{t('Owner')}</dt><dd><Link to={'/admin/ads/verify?user=' + c.owner}><bdi dir="ltr">{c.owner}</bdi></Link></dd></div>
        <div><dt>{t('Score')}</dt><dd className="num">{n(c.score)} · {n(c.q, { style: 'percent', maximumFractionDigits: 0 })}</dd></div>
        <div><dt>{t('Earned')}</dt><dd><MoneyText minor={d.earned.minor} asset={d.earned.asset} /></dd></div>
        <div><dt>{t('Pending')}</dt><dd><MoneyText minor={d.pending.minor} asset={d.pending.asset} /></dd></div>
        <div><dt>{t('Posts')}</dt><dd className="num">{n(d.posts)}</dd></div>
        <div><dt>{t('Joins')}</dt><dd className="num">{n(d.joins)} <span className="muted small">({t('{n} voided', { n: n(d.voided) })})</span></dd></div>
      </dl>
      <AreaChart points={trend} height={150} yMax={100} format={(v) => n(v) + '%'} ariaLabel={t('Quality over the last days')} emptyText={t('No history yet')} />
      <form className="pub-edit" noValidate onSubmit={(e) => { e.preventDefault(); submit() }}>
        <div className="field-row">
          {group ? (
            <Field label={t('Score tier')} hint={t('The tier decides the rate; edit tiers on the Pricing tab.')}>
              <Select value={tier} onChange={(e) => setTier(e.target.value)}>
                {!tiers.data?.tiers.some((x) => x.key === tier) && <option value={tier}>{tier || '—'}</option>}
                {(tiers.data?.tiers ?? []).map((x) => <option key={x.key} value={x.key}>{x.title || x.key} · {money(x.rate.minor, x.rate.asset)}</option>)}
              </Select>
            </Field>
          ) : (
            <Field label={t('Rate per 1000 joins ({asset})', { asset: ASSET })} error={rateBad ? t('Enter a positive amount with at most 9 decimals.') : undefined}>
              <TextInput ltr inputMode="decimal" value={rate} onChange={(e) => setRate(e.target.value)} />
            </Field>
          )}
          <Field label={t('Posts per day')} hint={t('At most 50')} error={capBad ? t('A whole number from 0 to 50') : undefined}>
            <TextInput ltr inputMode="numeric" value={cap} onChange={(e) => setCap(e.target.value)} />
          </Field>
        </div>
        <div className="actions pub-actions">
          <Button type="submit" loading={busy} disabled={rateBad || capBad}>{t('Save')}</Button>
          {!banned && <Button variant="secondary" icon={Power} disabled={busy} onClick={() => void save({ enabled: c.state === 'disabled' }, c.state === 'disabled' ? t('Enabled') : t('Disabled'))}>{c.state === 'disabled' ? t('Enable') : t('Disable')}</Button>}
          {banned ? <Button variant="secondary" icon={BanIcon} disabled={busy} onClick={() => void unban()}>{t('Lift ban')}</Button> : <Button variant="danger" icon={BanIcon} disabled={busy} onClick={() => setBan(true)}>{t('Ban')}</Button>}
        </div>
      </form>
      <div className="pub-links">
        <LinkButton to={'/admin/ads/verify' + sourceQ} variant="secondary" size="sm" icon={ShieldCheck}>{t('Verification')}</LinkButton>
        <LinkButton to={'/admin/ads/audit?by=chat&id=' + c.id} variant="secondary" size="sm" icon={History}>{t('Full audit')}</LinkButton>
      </div>
      <h3 className="pub-h3">{t('Recent posts')}</h3>
      {posts.items.length === 0 ? <p className="muted small">{posts.loading ? '…' : t('No posts yet.')}</p> : (
        <ul className="pub-posts">
          {posts.items.slice(0, 5).map((e) => (
            <li key={e.id}><DateText iso={e.at} style="datetime" /><span className="muted small">{e.campaign ? t('Campaign {id}', { id: n(e.campaign) }) : ''}</span></li>
          ))}
        </ul>
      )}
      {ban && <BanDialog target="chat" id={c.id} name={c.title} onClose={() => setBan(false)} onDone={() => { setBan(false); onSaved() }} />}
      <div className="actions"><Button variant="secondary" onClick={onClose}>{t('Close')}</Button></div>
    </div>
  )
}
