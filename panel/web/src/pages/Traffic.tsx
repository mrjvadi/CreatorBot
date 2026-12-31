import { useState, type FormEvent } from 'react'
import { Gauge } from 'lucide-react'
import { newIntent, traffic, type TrafficStatus } from '../api'
import { useT } from '../i18n'
import { describe, n, useLoad } from '../lib'
import { Button, EmptyState, ErrorState, Field, MoneyText, Notice, PageHeader, Skeleton, TextInput, useErrorText } from '../ui'

export const gb = (bytes: number) => Math.round((bytes / 1e9) * 100) / 100

export function TrafficFacts({ st }: { st: TrafficStatus }) {
  const { t } = useT()
  const rows: [string, number][] = [
    [t('Total traffic'), st.granted_bytes],
    [t('Used traffic'), st.used_bytes],
    [t('Remaining traffic'), st.remaining_bytes],
    [t('Over traffic'), st.over_bytes],
  ]
  return <div className="cat-plans">{rows.map(([label, bytes]) => (
    <section className="card" key={label}><h2>{label}</h2><p><bdi dir="ltr">{n(gb(bytes))} GB</bdi></p></section>
  ))}</div>
}

export function TrafficBots({ st }: { st: TrafficStatus }) {
  const { t } = useT()
  if (!st.bots.length) return null
  return <section className="card"><h2>{t('Usage by bot')}</h2>
    <ul>{st.bots.map((b) => <li key={b.instance}>
      <strong>{b.title || b.product || b.instance}</strong>{' '}
      <span><bdi dir="ltr">{n(gb(b.used_bytes))} GB</bdi></span>{' '}
      <span>{t('Download')} <bdi dir="ltr">{n(gb(b.download_bytes))} GB</bdi></span>{' '}
      <span>{t('Upload')} <bdi dir="ltr">{n(gb(b.upload_bytes))} GB</bdi></span>
    </li>)}</ul></section>
}

// The purchase section exists only after the account passes its traffic;
// before that this page shows nothing to buy (LAW-TRAFFIC-01).
export function TrafficPage() {
  const { t } = useT()
  const [list, reload] = useLoad(traffic.status, [])
  const [units, setUnits] = useState('')
  const [key, setKey] = useState(newIntent)
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  const [error, setError] = useState('')
  const errorText = useErrorText()
  async function buy(e: FormEvent) {
    e.preventDefault()
    if (busy) return
    setBusy(true); setError('')
    try {
      await traffic.purchase(Number(units), key)
      setKey(newIntent()); setMsg(t('Traffic added to your account.')); reload()
    } catch (err) { setError(errorText(describe(err))) } finally { setBusy(false) }
  }
  return <>
    <PageHeader title={t('Account traffic')} lead={t('Shared traffic for all your bots')} />
    {msg && <Notice tone="ok" onDismiss={() => setMsg('')}>{msg}</Notice>}
    {list.state === 'loading' && <Skeleton.Page />}
    {list.state === 'error' && <ErrorState error={list.error} onRetry={reload} />}
    {list.state === 'ok' && !list.data.open && <EmptyState icon={Gauge} title={t('Account traffic')} />}
    {list.state === 'ok' && list.data.open && <>
      <Notice tone="warn">{t('Your account has passed its traffic. Buy traffic to continue.')}</Notice>
      <TrafficFacts st={list.data} />
      <TrafficBots st={list.data} />
      <section className="card"><h2>{t('Buy traffic')}</h2>
        {!list.data.price_set
          ? <Notice tone="warn">{t('Traffic price is not set yet.')}</Notice>
          : <form onSubmit={(e) => void buy(e)}>
            <p><MoneyText minor={list.data.price_nano_ton ?? 0} asset="TON" /> / <bdi dir="ltr">{n(gb(list.data.price_unit_bytes ?? 0))} GB</bdi></p>
            <Field label={t('Traffic units')} required>
              <TextInput type="number" min={1} required value={units} onChange={(e) => setUnits(e.target.value)} />
            </Field>
            {error && <Notice tone="error">{error}</Notice>}
            <Button type="submit" loading={busy}>{t('Buy traffic')}</Button>
          </form>}
      </section>
    </>}
  </>
}
