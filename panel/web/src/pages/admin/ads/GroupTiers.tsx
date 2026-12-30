import { useState } from 'react'
import { Plus, Trash2 } from 'lucide-react'
import { adminPublishers, type GroupTier } from '../../../publishersApi'
import { useT } from '../../../i18n'
import { money, n, toMinor } from '../../../lib'
import { Button, Card, CardHeader, ErrorState, Field, IconButton, Notice, Skeleton, TextInput, useToast } from '../../../ui'
import { adsCall, useFail, useLive } from '../shared'
import { ASSET } from './pubParts'

// The table that turns a group's score into what it earns per 1000 joins.
// Same rules as the service: scores rise within 0..100, rates never fall.

type Row = { key: string; title: string; score: string; rate: string }
const digits = (s: string) => s.trim().replace(/[۰-۹]/g, (d) => String('۰۱۲۳۴۵۶۷۸۹'.indexOf(d))).replace(/[٠-٩]/g, (d) => String('٠١٢٣٤٥٦٧٨٩'.indexOf(d)))
const rateOf = (s: string): number | null => (digits(s) === '0' ? 0 : toMinor(s))

export function GroupTiers() {
  const { t } = useT()
  const d = useLive(() => adsCall(adminPublishers.tiers()), [])
  if (d.loading) return <Card><Skeleton.Form fields={2} /></Card>
  if (d.error || !d.data) return <ErrorState error={d.error ?? ''} onRetry={d.reload} title={t('Group rates could not be loaded')} />
  return <Editor key={d.updatedAt} initial={d.data.tiers} t={t} />
}

function Editor({ initial, t }: { initial: GroupTier[]; t: ReturnType<typeof useT>['t'] }) {
  const toast = useToast()
  const fail = useFail()
  const mk = (x: GroupTier[]): Row[] => x.map((g) => ({ key: g.key, title: g.title, score: String(g.min_score), rate: String(g.rate.minor / 1e9) }))
  const [base, setBase] = useState(() => mk(initial))
  const [rows, setRows] = useState(base)
  const [busy, setBusy] = useState(false)
  const [show, setShow] = useState(false)
  const dirty = JSON.stringify(rows) !== JSON.stringify(base)

  const err = (() => {
    if (rows.length === 0) return t('Add at least one tier')
    let prevS = -1
    let prevR = -1
    for (const r of rows) {
      const s = Number(digits(r.score))
      const m = rateOf(r.rate)
      if (!r.title.trim()) return t('Every tier needs a name.')
      if (!Number.isInteger(s) || s < 0 || s > 100) return t('Scores are whole numbers from 0 to 100.')
      if (s <= prevS) return t('Scores must rise from one tier to the next.')
      if (m === null) return t('Enter each rate as an amount with at most 9 decimals.')
      if (m < prevR) return t('A higher score must never earn a lower rate.')
      prevS = s
      prevR = m
    }
    return ''
  })()
  const set = (i: number, p: Partial<Row>) => setRows((x) => x.map((r, j) => (j === i ? { ...r, ...p } : r)))
  const add = () => {
    const last = rows[rows.length - 1]
    let k = rows.length + 1
    while (rows.some((r) => r.key === 'tier-' + k)) k++
    setRows([...rows, { key: 'tier-' + k, title: '', score: last ? String(Math.min(100, Number(digits(last.score)) + 10)) : '0', rate: last?.rate ?? '1' }])
  }
  async function save() {
    setShow(true)
    if (err) return
    setBusy(true)
    try {
      const out = await adsCall(adminPublishers.saveTiers({ tiers: rows.map((r) => ({ key: r.key, title: r.title.trim(), min_score: Number(digits(r.score)), rate: { asset: ASSET, minor: rateOf(r.rate) ?? 0 } })) }))
      const nb = mk(out.tiers)
      setBase(nb)
      setRows(nb)
      setShow(false)
      toast('ok', t('Saved'))
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card>
      <CardHeader title={t('Group rates')} lead={t('A group’s score decides its tier. Each tier pays this much per 1000 members who join and stay ({asset}).', { asset: ASSET })} />
      <div className="stack-sm">
        {rows.map((r, i) => {
          const m = rateOf(r.rate)
          return (
            <div className="pub-tier" key={r.key}>
              <Field label={t('Tier name')}><TextInput value={r.title} onChange={(e) => set(i, { title: e.target.value })} /></Field>
              <Field label={t('From score')}><TextInput ltr inputMode="numeric" value={r.score} onChange={(e) => set(i, { score: e.target.value })} /></Field>
              <Field label={t('Rate per 1000')} hint={m !== null ? money(m, ASSET) : undefined}><TextInput ltr inputMode="decimal" value={r.rate} onChange={(e) => set(i, { rate: e.target.value })} /></Field>
              <IconButton icon={Trash2} variant="danger" label={t('Remove tier {n}', { n: n(i + 1) })} onClick={() => setRows((x) => x.filter((_, j) => j !== i))} />
            </div>
          )
        })}
        {show && err && <Notice tone="error">{err}</Notice>}
        <div className="actions pub-tier-actions">
          <Button variant="secondary" icon={Plus} onClick={add}>{t('Add tier')}</Button>
          {dirty && <Button variant="secondary" disabled={busy} onClick={() => { setRows(base); setShow(false) }}>{t('Discard')}</Button>}
          <Button loading={busy} disabled={!dirty} onClick={() => void save()}>{t('Save group rates')}</Button>
        </div>
      </div>
    </Card>
  )
}
