import { useState, type FormEvent } from 'react'
import { Gauge } from 'lucide-react'
import { adminTraffic, newIntent, type TrafficStatus } from '../../api'
import { useT } from '../../i18n'
import { describe, n, useLoad } from '../../lib'
import { Button, EmptyState, ErrorState, Field, Notice, PageHeader, Skeleton, TextInput, useErrorText } from '../../ui'
import { gb, TrafficBots, TrafficFacts } from '../Traffic'

// Management traffic report: every account's total/used/remaining, usage
// per bot, and the audited edit of one account's total traffic.
export function AdminTrafficPage() {
  const { t } = useT()
  const [list, reload] = useLoad(adminTraffic.list, [])
  const [editing, setEditing] = useState<TrafficStatus | null>(null)
  const [total, setTotal] = useState('')
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  const [error, setError] = useState('')
  const errorText = useErrorText()
  async function save(e: FormEvent) {
    e.preventDefault()
    if (!editing || busy) return
    setBusy(true); setError('')
    try {
      await adminTraffic.edit(editing.user, Math.round(Number(total) * 1e9), reason.trim(), newIntent())
      setEditing(null); setMsg(t('Traffic saved.')); reload()
    } catch (err) { setError(errorText(describe(err))) } finally { setBusy(false) }
  }
  return <>
    <PageHeader title={t('Customer traffic accounts')} lead={t('Shared traffic for all your bots')} />
    {msg && <Notice tone="ok" onDismiss={() => setMsg('')}>{msg}</Notice>}
    {list.state === 'loading' && <Skeleton.Page />}
    {list.state === 'error' && <ErrorState error={list.error} onRetry={reload} />}
    {list.state === 'ok' && list.data.accounts.length === 0 && <EmptyState icon={Gauge} title={t('No traffic accounts yet')} />}
    {list.state === 'ok' && list.data.accounts.map((st) => (
      <section className="card" key={st.user}>
        <h2><bdi dir="ltr">{st.user}</bdi></h2>
        <TrafficFacts st={st} />
        <TrafficBots st={st} />
        <Button variant="secondary" onClick={() => { setEditing(st); setTotal(String(st.granted_bytes / 1e9)); setReason('') }}>
          {t('Edit account traffic')}
        </Button>
        {editing?.user === st.user && <form onSubmit={(e) => void save(e)}>
          <Field label={t('New total traffic in GB')} required>
            <TextInput type="number" min={0} step="any" required value={total} onChange={(e) => setTotal(e.target.value)} />
          </Field>
          <Field label={t('Reason')} required>
            <TextInput required maxLength={200} value={reason} onChange={(e) => setReason(e.target.value)} />
          </Field>
          {error && <Notice tone="error">{error}</Notice>}
          <Button type="submit" loading={busy}>{t('Save traffic')}</Button>
          <span>{n(gb(st.used_bytes))} GB</span>
        </form>}
      </section>
    ))}
  </>
}
