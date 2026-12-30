import { useMemo, useState } from 'react'
import { Plus, Trash2 } from 'lucide-react'
import { api, type AdsSettings, type Tier } from '../../../api'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Button, Card, CardHeader, Field, IconButton, Notice, Select, Skeleton, TextInput, useToast } from '../../../ui'
import { adsCall, useFail, useLive } from '../shared'
import { AdsLayout } from './Layout'
import { GroupTiers } from './GroupTiers'
import { PlatformButtonsCard } from './PlatformButtonsCard'

const UNITS: { key: string; one: string; many: string; s: number }[] = [
  { key: 'minute(s)', one: 'minute', many: 'minutes', s: 60 },
  { key: 'hour(s)', one: 'hour', many: 'hours', s: 3600 },
  { key: 'day(s)', one: 'day', many: 'days', s: 86400 },
]
type Row = { v: string; u: number; share: string }

function human(sec: number): { v: number; u: number } {
  for (let i = UNITS.length - 1; i >= 0; i--) {
    const u = UNITS[i]!
    if (sec % u.s === 0 && sec >= u.s) return { v: sec / u.s, u: i }
  }
  return { v: sec, u: 0 }
}
const num = (s: string) => Number(s.trim().replace('٫', '.').replace(/[۰-۹]/g, (d) => String('۰۱۲۳۴۵۶۷۸۹'.indexOf(d))))

export function AdsPricingPage() {
  const { t } = useT()
  const s = useLive(() => adsCall(api.adminAds.settings()), [])
  const lead = t('How a member’s stay is paid, and what the platform keeps.')
  if (s.loading)
    return (
      <AdsLayout lead={lead}>
        <Skeleton.Form fields={4} />
      </AdsLayout>
    )
  if (s.error || !s.data) return <AdsLayout lead={lead} error={s.error ?? ''} onRetry={s.reload} />
  return (
    <AdsLayout lead={lead}>
      <GroupTiers />
      <PricingForm key={s.updatedAt} initial={s.data} />
    </AdsLayout>
  )
}

function PricingForm({ initial }: { initial: AdsSettings }) {
  const { t, tn } = useT()
  const toast = useToast()
  const fail = useFail()
  const mk = (x: AdsSettings) => ({
    buttons: x.platform_buttons ?? ('free' as const),
    fee: String(x.fee_bps / 100),
    free: String((x.free_share_bps ?? 0) / 100),
    hold: String(x.hold_below ?? 0),
    cap: String(x.publisher_daily_cap ?? 0),
    minScore: String(x.group_min_score ?? 0),
    tiers: x.tiers.map((y): Row => {
      const h = human(y.min_stay_s)
      return { v: String(h.v), u: h.u, share: String(y.share_bps / 100) }
    }),
  })
  const [base, setBase] = useState(() => mk(initial))
  const [f, setF] = useState(base)
  const [busy, setBusy] = useState(false)
  const [showErr, setShowErr] = useState(false)
  const dirty = JSON.stringify(f) !== JSON.stringify(base)

  const errs = useMemo(() => {
    const e: { fee?: string; free?: string; hold?: string; cap?: string; minScore?: string; tiers: (string | undefined)[]; order?: string } = { tiers: [] }
    const pct = (s: string) => s.trim() !== '' && Number.isFinite(num(s)) && num(s) >= 0 && num(s) <= 100
    if (!pct(f.fee)) e.fee = t('A percentage from 0 to 100')
    if (!pct(f.free)) e.free = t('A percentage from 0 to 100')
    const h = num(f.hold)
    if (f.hold.trim() === '' || !Number.isInteger(h) || h < 0 || h > 100) e.hold = t('A whole number from 0 to 100')
    const cap = num(f.cap)
    if (f.cap.trim() === '' || !Number.isInteger(cap) || cap < 0 || cap > 50) e.cap = t('A whole number from 0 to 50')
    const ms = num(f.minScore)
    if (f.minScore.trim() === '' || !Number.isInteger(ms) || ms < 0 || ms > 100) e.minScore = t('A whole number from 0 to 100')
    let prevS = 0
    let prevP = -1
    f.tiers.forEach((x, i) => {
      const v = num(x.v)
      const sec = v * UNITS[x.u]!.s
      if (!(v > 0)) e.tiers[i] = t('Enter how long (more than zero)')
      else if (!pct(x.share)) e.tiers[i] = t('A percentage from 0 to 100')
      else if (sec <= prevS || num(x.share) <= prevP) e.order = t('Tiers must increase in both stay and share.')
      prevS = sec
      prevP = num(x.share)
    })
    if (f.tiers.length === 0) e.order = t('Add at least one tier')
    return e
  }, [f, t])
  const valid = !errs.fee && !errs.free && !errs.hold && !errs.cap && !errs.minScore && !errs.order && errs.tiers.every((x) => !x)

  const setTier = (i: number, patch: Partial<Row>) => setF((p) => ({ ...p, tiers: p.tiers.map((x, j) => (j === i ? { ...x, ...patch } : x)) }))

  async function save() {
    setShowErr(true)
    if (!valid) return
    const out: Tier[] = f.tiers.map((x) => ({ min_stay_s: Math.round(num(x.v) * UNITS[x.u]!.s), share_bps: Math.round(num(x.share) * 100) }))
    setBusy(true)
    try {
      const saved = await api.adminAds.saveSettings({ asset: initial.asset, fee_bps: Math.round(num(f.fee) * 100), free_share_bps: Math.round(num(f.free) * 100), hold_below: Math.round(num(f.hold)), publisher_daily_cap: Math.round(num(f.cap)), group_min_score: Math.round(num(f.minScore)), tiers: out, ...(f.buttons !== base.buttons && { platform_buttons: f.buttons }) })
      const nb = mk(saved)
      setBase(nb)
      setF(nb)
      setShowErr(false)
      toast('ok', t('Saved'))
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  const E = (x?: string) => (showErr ? x : undefined)

  return (
    <form className="pricing" onSubmit={(e) => { e.preventDefault(); void save() }} noValidate>
      <p className="muted small">{t('Unit of account: {asset}', { asset: initial.asset })}</p>
      <div className="pricing-grid">
        <div className="stack">
          {initial.platform_buttons && <PlatformButtonsCard value={f.buttons} onChange={(buttons) => setF({ ...f, buttons })} counts={initial} />}
          <Card>
            <CardHeader title={t('Platform fee')} lead={t('Taken off every payout and moved to the platform’s revenue account.')} />
            <div className="field-row">
              <Field label={t('Fee (%)')} error={E(errs.fee)}>
                <div className="suffix"><TextInput ltr inputMode="decimal" value={f.fee} onChange={(e) => setF({ ...f, fee: e.target.value })} /><span aria-hidden>{t('%')}</span></div>
              </Field>
              <Field label={t('Free bots’ share (%)')} hint={t('What a free-plan bot’s renter receives of a member’s worth, before the fee; the platform keeps the rest as rent. Paid bots receive all of it.')} error={E(errs.free)}>
                <div className="suffix"><TextInput ltr inputMode="decimal" value={f.free} onChange={(e) => setF({ ...f, free: e.target.value })} /><span aria-hidden>{t('%')}</span></div>
              </Field>
            </div>
          </Card>
          <Card>
            <CardHeader title={t('Trust')} />
            <Field label={t('Hold payouts below a trust score of')} hint={t('Each bot is scored 0–100 from its last month: members who leave within minutes, joins in bursts, accounts that quick-leave everywhere, low retention. A day’s payout for a bot under this line waits on the Payouts tab for you to release or void. 0 never holds.')} error={E(errs.hold)}>
              <TextInput ltr inputMode="numeric" value={f.hold} onChange={(e) => setF({ ...f, hold: e.target.value })} className="w-sm" />
            </Field>
          </Card>
          <Card>
            <CardHeader title={t('Publishers')} lead={t('Defaults for channels and groups that post ads.')} />
            <div className="field-row">
              <Field label={t('Posts per chat per day')} hint={t('A chat’s owner may lower this, never raise it. 0 uses the default of 3.')} error={E(errs.cap)}>
                <TextInput ltr inputMode="numeric" value={f.cap} onChange={(e) => setF({ ...f, cap: e.target.value })} className="w-sm" />
              </Field>
              <Field label={t('Minimum group score')} hint={t('A group becomes active after its measuring week at this score or higher. 0 uses the default of 50.')} error={E(errs.minScore)}>
                <TextInput ltr inputMode="numeric" value={f.minScore} onChange={(e) => setF({ ...f, minScore: e.target.value })} className="w-sm" />
              </Field>
            </div>
          </Card>
          <Card>
            <CardHeader title={t('Stay tiers')} lead={t('A member who has stayed at least this long earns this share of the sponsor’s price. Tiers must increase in both stay and share; the top one is the full term.')} />
            <div className="stack-sm">
              {f.tiers.map((x, i) => (
                <div className="tier" key={i}>
                  <Field label={t('Stay')} error={E(errs.tiers[i])}>
                    <TextInput ltr inputMode="decimal" value={x.v} onChange={(e) => setTier(i, { v: e.target.value })} />
                  </Field>
                  <Field label={t('Unit')}>
                    <Select value={x.u} onChange={(e) => setTier(i, { u: Number(e.target.value) })}>
                      {UNITS.map((u, j) => <option key={u.key} value={j}>{t(u.key)}</option>)}
                    </Select>
                  </Field>
                  <Field label={t('Share')}>
                    <div className="suffix"><TextInput ltr inputMode="decimal" value={x.share} onChange={(e) => setTier(i, { share: e.target.value })} /><span aria-hidden>{t('%')}</span></div>
                  </Field>
                  <IconButton icon={Trash2} variant="danger" label={t('Remove tier {n}', { n: n(i + 1) })} onClick={() => setF((p) => ({ ...p, tiers: p.tiers.filter((_, j) => j !== i) }))} />
                </div>
              ))}
              {showErr && errs.order && <Notice tone="error">{errs.order}</Notice>}
              <div>
                <Button variant="secondary" icon={Plus} onClick={() => setF((p) => ({ ...p, tiers: [...p.tiers, { v: '1', u: 2, share: '100' }] }))}>{t('Add tier')}</Button>
              </div>
            </div>
          </Card>
        </div>
        <Card className="pricing-preview">
          <CardHeader title={t('What this means')} />
          <ul className="preview">
            <li>{t('The platform keeps {fee}% of every payout.', { fee: n(num(f.fee) || 0) })}</li>
            <li>{t('A free bot’s owner receives {share}% of a member’s worth; a paid bot’s owner receives all of it.', { share: n(num(f.free) || 0) })}</li>
            <li>{Number(f.hold) > 0 ? t('A day’s payout of a bot scoring under {h} waits for your review.', { h: n(num(f.hold) || 0) }) : t('No payout is held for review.')}</li>
            {f.tiers.map((x, i) => (
              <li key={i}>{t('A member who stays at least {v} {u} brings {share}% of the price.', { v: n(num(x.v) || 0), u: tn(UNITS[x.u]!.one, UNITS[x.u]!.many, num(x.v) || 0), share: n(num(x.share) || 0) })}</li>
            ))}
          </ul>
        </Card>
      </div>
      <div className="savebar" role="region" aria-label={t('Save changes')}>
        <span className={'savebar-state' + (dirty ? ' dirty' : '')} role="status" aria-live="polite">
          {dirty ? t('You have unsaved changes') : t('All changes saved')}
        </span>
        {dirty && <Button variant="secondary" onClick={() => { setF(base); setShowErr(false) }} disabled={busy}>{t('Discard')}</Button>}
        <Button type="submit" loading={busy} disabled={!dirty}>{t('Save changes')}</Button>
      </div>
    </form>
  )
}
