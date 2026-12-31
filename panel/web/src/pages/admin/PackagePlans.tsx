import { useId, useState, type FormEvent, type ReactNode } from 'react'
import { Boxes, Check, Clock, Cpu, Eye, EyeOff, HardDrive, Layers, Plus, Sparkles, TriangleAlert, Users, X } from 'lucide-react'
import { adminCatalog, adminPackages, newIntent, type AdminPackagePlanBody, type AdminCatalogProduct, type PackageList, type PackagePlan } from '../../api'
import { useT } from '../../i18n'
import { describe, n, toMinor, useLoad } from '../../lib'
import { Badge, Button, Dialog, EmptyState, ErrorState, Field, MoneyText, Notice, Select, Skeleton, StatusChip, Switch, TextInput, useErrorText } from '../../ui'
import { cpuText, daysLeft, ramText } from '../packages'
import '../../styles/pages/admin-catalog.css'

// Operator side of resource packages: the package plans (create, archive, see
// where they install) and a user's packages. creator owns every rule.

export function TagInput({ tags, onChange, label, hint }: { tags: string[]; onChange: (t: string[]) => void; label: string; hint?: string }) {
  const { t } = useT()
  const [draft, setDraft] = useState('')
  const add = () => {
    const v = draft.trim()
    if (v && v.length <= 32 && !tags.includes(v) && tags.length < 8) onChange([...tags, v])
    setDraft('')
  }
  return (
    <Field label={label} hint={hint}>
      <div className="cat-taginput">
        {tags.length > 0 && <div className="cat-tags">{tags.map((x) => <button key={x} type="button" className="cat-tag is-removable" aria-label={x + ' ×'} onClick={() => onChange(tags.filter((y) => y !== x))}>{x}<X aria-hidden /></button>)}</div>}
        <div className="cat-taginput-row">
          <TextInput value={draft} maxLength={32} placeholder={t('Add a tag')} onChange={(e) => setDraft(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); add() } }} />
          <Button variant="secondary" onClick={add}>{t('Add')}</Button>
        </div>
      </div>
    </Field>
  )
}

export function Where({ tags, free, total, none }: { tags?: string[]; free?: number; total?: number; none?: boolean }) {
  const { t } = useT()
  const list = tags ?? []
  return (
    <div className="cat-where">
      <div className="cat-where-line">
        <span className="cat-where-k">{list.length ? t('Installs on') : t('Installs on servers that accept plans without tags')}</span>
        {list.map((x) => <Badge key={x} tone="info">{x}</Badge>)}
      </div>
      {none
        ? <StatusChip tone="warn" icon={TriangleAlert}>{t('No server carries this tag')}</StatusChip>
        : <span className="cat-where-slots">{t('{free} free of {total}', { free: n(free ?? 0), total: n(total ?? 0) })}</span>}
    </div>
  )
}

function Fact({ icon: Icon, children }: { icon: typeof Clock; children: ReactNode }) {
  return <li><Icon aria-hidden />{children}</li>
}

// One plan or package as the operator sees it: price first, limits as short
// facts, where it installs, and the store switch on its own row.
export function PlanCard({ title, free, price, termDays, facts, hidden, where, onToggle }: {
  title: string; free: boolean; price: { minor: number | string; asset: string }; termDays: number
  facts: ReactNode; hidden: boolean; where: ReactNode; onToggle: () => void
}) {
  const { t } = useT()
  return (
    <article className={'cat-plan' + (hidden ? ' is-hidden' : '')}>
      <header className="cat-plan-head">
        <h3>{title}</h3>
        {hidden ? <StatusChip tone="neutral" icon={EyeOff}>{t('Hidden from store')}</StatusChip> : free ? <StatusChip tone="ok" icon={Sparkles}>{t('Free')}</StatusChip> : null}
      </header>
      <div className="cat-price">
        <strong>{free ? t('Free') : <MoneyText minor={price.minor} asset={price.asset} />}</strong>
        <span>{t('{n} days', { n: n(termDays) })}</span>
      </div>
      <ul className="cat-facts">{facts}</ul>
      {where}
      <div className="cat-plan-foot">
        <Switch checked={!hidden} onChange={onToggle} label={t('In the store')} hint={t(hidden ? 'Hidden from store' : 'Product available for sale')} />
      </div>
    </article>
  )
}

export function PlanFacts({ plan }: { plan: PackagePlan }) {
  const { t } = useT()
  return <>
    <Fact icon={Layers}>{t('{n} bots', { n: n(plan.max_bots) })}</Fact>
    <Fact icon={HardDrive}>{ramText(t, plan.ram_mb)}</Fact>
    <Fact icon={Cpu}>{cpuText(t, plan.cpu_millis)}</Fact>
    <Fact icon={Boxes}>{plan.all_products ? t('Any kind of bot') : plan.products.map((x) => x.title).join('، ')}</Fact>
    {plan.max_per_user ? <Fact icon={Users}>{t('At most {n} per customer', { n: n(plan.max_per_user) })}</Fact> : null}
  </>
}
export { Fact }

export function PackagePlansSection({ products, creating, setCreating }: { products: AdminCatalogProduct[]; creating: boolean; setCreating: (v: boolean) => void }) {
  const { t } = useT()
  const errorText = useErrorText()
  const [list, reload] = useLoad(adminPackages.plans, [])
  const [msg, setMsg] = useState('')
  const [err, setErr] = useState('')
  const [target, setTarget] = useState<PackagePlan | null>(null)
  const [busy, setBusy] = useState(false)
  async function toggle(p: PackagePlan) {
    if (busy) return
    setErr('')
    setBusy(true)
    try {
      await adminCatalog.visibility('package_plan', p.id, !p.archived)
      setTarget(null)
      reload()
    } catch (e) {
      setErr(errorText(describe(e)))
    } finally {
      setBusy(false)
    }
  }
  return (
    <section className="cat-product" aria-labelledby="pkp-h">
      <header className="cat-product-head">
        <div className="cat-product-title">
          <h2 id="pkp-h">{t('Packages')}</h2>
          <p>{t('A customer buys a package and creates bots inside it until a limit is reached.')}</p>
        </div>
        <div className="cat-product-actions">
          <Button variant="secondary" icon={Plus} onClick={() => setCreating(true)}>{t('Add a package')}</Button>
        </div>
      </header>
      {msg && <Notice tone="ok">{msg}</Notice>}
      {err && <Notice tone="error">{err}</Notice>}
      {list.state === 'loading' && <Skeleton.List rows={2} />}
      {list.state === 'error' && <ErrorState error={list.error} onRetry={reload} />}
      {list.state === 'ok' && (list.data.items.length === 0
        ? <EmptyState icon={Boxes} title={t('No package plans yet')} action={<Button icon={Plus} onClick={() => setCreating(true)}>{t('Add a package')}</Button>} />
        : <div className="cat-plans">{list.data.items.map((p) => (
          <PlanCard key={p.id} title={p.title} free={p.free} price={p.price} termDays={p.term_days} hidden={!!p.archived}
            facts={<PlanFacts plan={p} />} where={<Where tags={p.server_tags} free={p.free_slots} total={p.total_slots} none={p.no_server} />}
            onToggle={() => setTarget(p)} />
        ))}</div>)}
      {list.state === 'ok' && (list.data.product_quotas ?? []).length > 0 && (
        <p className="cat-quota"><strong>{t('Each bot counts in a package as:')}</strong> {(list.data.product_quotas ?? []).map((q) => `${q.title} ${ramText(t, q.quota_mb)} / ${cpuText(t, q.cpu_millis)}`).join('، ')}</p>
      )}
      {target && <Dialog open title={target.title} onClose={() => { if (!busy) setTarget(null) }} actions={<>
        <Button variant="ghost" disabled={busy} onClick={() => setTarget(null)}>{t('Cancel')}</Button>
        <Button loading={busy} onClick={() => void toggle(target)}>{t(!target.archived ? 'Hide from store' : 'Show in store')}</Button>
      </>}>
        <p>{t(!target.archived ? 'New customers will no longer see this offer. Existing subscriptions stay active.' : 'Make this offer available to new customers.')}</p>
        {err && <Notice tone="error">{err}</Notice>}
      </Dialog>}
      {creating && <NewPackagePlan products={products} close={() => setCreating(false)} saved={() => { setCreating(false); setMsg(t('Package added')); reload() }} />}
    </section>
  )
}

// What the customer will see, updated while the operator types.
export function PlanPreview({ title, free, priceText, days, facts }: { title: string; free: boolean; priceText: string; days: string; facts: ReactNode }) {
  const { t } = useT()
  const minor = toMinor(priceText)
  return (
    <aside className="cat-preview" aria-label={t('What the customer sees')}>
      <p className="cat-preview-k"><Eye aria-hidden />{t('What the customer sees')}</p>
      <div className="cat-plan is-preview">
        <header className="cat-plan-head"><h3>{title.trim() || t('Plan name')}</h3>{free && <StatusChip tone="ok" icon={Sparkles}>{t('Free')}</StatusChip>}</header>
        <div className="cat-price">
          <strong>{free ? t('Free') : minor && minor > 0 ? <MoneyText minor={minor} asset="TON" /> : '—'}</strong>
          <span>{t('{n} days', { n: n(Number(days) || 0) })}</span>
        </div>
        <ul className="cat-facts">{facts}</ul>
      </div>
    </aside>
  )
}

function NewPackagePlan({ products, close, saved }: { products: AdminCatalogProduct[]; close: () => void; saved: () => void }) {
  const { t } = useT()
  const formId = useId()
  const [key] = useState(newIntent)
  const [v, setV] = useState({ title: '', free: false, price: '', days: '30', grace: '0', bots: '4', ram: '240', cpu: '400', per: '', traffic: '', renewable: true })
  const set = (k: keyof typeof v, x: string | boolean) => setV((o) => ({ ...o, [k]: x }))
  const [tags, setTags] = useState<string[]>([])
  const [picked, setPicked] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const errorText = useErrorText()
  const preset = (free: boolean) => setV((o) => free
    ? { ...o, free: true, price: '', days: '30', grace: '0', bots: '1', ram: '120', cpu: '200', per: '1' }
    : { ...o, free: false, days: '30', grace: '0', bots: '4', ram: '240', cpu: '400', per: '' })
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy) return
    const price = v.free ? 0 : toMinor(v.price)
    if (v.traffic === '' || Number(v.traffic) < 0) return setError(t('Enter the plan traffic in GB.'))
    if (price === null || (!v.free && price <= 0)) return setError(t('Enter a positive price in TON.'))
    const body: AdminPackagePlanBody = {
      key, title: v.title.trim(), free: v.free, price_minor: price, term_days: Number(v.days), grace_days: Number(v.grace),
      renewable: v.renewable, max_bots: Number(v.bots), ram_mb: Number(v.ram), cpu_millis: Number(v.cpu), traffic_bytes: Math.round(Number(v.traffic) * 1e9),
      products: picked, server_tags: tags, ...(v.per ? { max_per_user: Number(v.per) } : {}),
    }
    setError('')
    setBusy(true)
    try {
      await adminPackages.create(body)
      saved()
    } catch (e) {
      setError(errorText(describe(e)))
    } finally {
      setBusy(false)
    }
  }
  const facts = <>
    <Fact icon={Layers}>{t('{n} bots', { n: n(Number(v.bots) || 0) })}</Fact>
    <Fact icon={HardDrive}>{ramText(t, Number(v.ram) || 0)}</Fact>
    <Fact icon={Cpu}>{cpuText(t, Number(v.cpu) || 0)}</Fact>
    <Fact icon={Boxes}>{picked.length === 0 ? t('Any kind of bot') : products.filter((p) => picked.includes(p.id)).map((p) => p.title).join('، ')}</Fact>
    {v.per ? <Fact icon={Users}>{t('At most {n} per customer', { n: n(Number(v.per)) })}</Fact> : null}
  </>
  return (
    <Dialog open title={t('Add a package')} onClose={() => { if (!busy) close() }} actions={<>
      <Button variant="ghost" disabled={busy} onClick={close}>{t('Cancel')}</Button>
      <Button type="submit" form={formId} loading={busy}>{t('Save')}</Button>
    </>}>
      <div className="cat-dialog">
        <form id={formId} onSubmit={(e) => void submit(e)} className="cat-form">
          <div className="cat-presets" role="group" aria-label={t('Quick start')}>
            <button type="button" className="cat-preset" onClick={() => preset(true)}><Sparkles aria-hidden />{t('Free package')}</button>
            <button type="button" className="cat-preset" onClick={() => preset(false)}><Layers aria-hidden />{t('Paid package')}</button>
          </div>
          <fieldset disabled={busy} className="cat-group">
            <legend>{t('Basics')}</legend>
            <Field label={t('Package name')} required><TextInput name="title" required maxLength={100} value={v.title} onChange={(e) => set('title', e.target.value)} /></Field>
            <div className="cat-cols">
              <Field label={t('Rental type')}>
                <Select value={v.free ? 'free' : 'paid'} onChange={(e) => set('free', e.target.value === 'free')}>
                  <option value="paid">{t('Paid rental')}</option>
                  <option value="free">{t('Free')}</option>
                </Select>
              </Field>
              {!v.free && <Field label={t('Price in TON')} required><TextInput inputMode="decimal" dir="ltr" required value={v.price} onChange={(e) => set('price', e.target.value)} /></Field>}
            </div>
          </fieldset>
          <fieldset disabled={busy} className="cat-group">
            <legend>{t('Term')}</legend>
            <div className="cat-cols">
              <Field label={t('Rental duration in days')} required><TextInput type="number" min={1} max={3650} required value={v.days} onChange={(e) => set('days', e.target.value)} /></Field>
              <Field label={t('Grace period in days')}><TextInput type="number" min={0} max={90} value={v.grace} onChange={(e) => set('grace', e.target.value)} /></Field>
            </div>
            <Switch checked={v.renewable} onChange={(x) => set('renewable', x)} label={t('Renewable')} />
          </fieldset>
          <fieldset disabled={busy} className="cat-group">
            <legend>{t('Limits')}</legend>
            <div className="cat-cols">
              <Field label={t('Most bots')} required><TextInput type="number" min={1} max={1000} required value={v.bots} onChange={(e) => set('bots', e.target.value)} /></Field>
              <Field label={t('RAM in MB')} required><TextInput type="number" min={1} required value={v.ram} onChange={(e) => set('ram', e.target.value)} /></Field>
              <Field label={t('CPU in thousandths of a core')} hint={t('1000 is one whole core.')} required><TextInput type="number" min={1} required value={v.cpu} onChange={(e) => set('cpu', e.target.value)} /></Field>
              <Field label={t('At most per customer')} hint={t('Leave empty for no limit. A free package is usually 1.')}><TextInput type="number" min={1} max={1000} value={v.per} onChange={(e) => set('per', e.target.value)} /></Field>
              <Field label={t('Plan traffic in GB')} required hint={t('Added to the customer account traffic balance when this plan is bought or renewed.')}><TextInput type="number" min={0} step="any" required value={v.traffic} onChange={(e) => set('traffic', e.target.value)} /></Field>
            </div>
            <Field label={t('Allowed kinds of bot')} hint={t('Leave all unchecked to allow every kind.')}>
              <div className="cat-checks">{products.map((p) => <label key={p.id} className="cat-check"><input type="checkbox" checked={picked.includes(p.id)} onChange={(e) => setPicked(e.target.checked ? [...picked, p.id] : picked.filter((x) => x !== p.id))} /><Check aria-hidden />{p.title}</label>)}</div>
            </Field>
          </fieldset>
          <fieldset disabled={busy} className="cat-group">
            <legend>{t('Where it installs')}</legend>
            <TagInput tags={tags} onChange={setTags} label={t('Server tags')} hint={t('Its bots install only on servers that carry one of these tags. With none, only servers that accept plans without tags.')} />
          </fieldset>
          {error && <Notice tone="error">{error}</Notice>}
        </form>
        <PlanPreview title={v.title} free={v.free} priceText={v.price} days={v.days} facts={facts} />
      </div>
    </Dialog>
  )
}

export function UserPackages({ user }: { user: string }) {
  const { t } = useT()
  const [l] = useLoad<PackageList>(() => adminPackages.ofUser(user), [user])
  if (l.state !== 'ok' || l.data.items.length === 0) return null
  return (
    <section className="card">
      <h2>{t('Packages')}</h2>
      <ul className="cat-userpk">
        {l.data.items.map((p) => (
          <li key={p.id}>
            <strong>{p.plan.title}</strong>
            <span className="cat-userpk-meta">
              <span>{t('{a} of {b} bots', { a: n(p.used.bots), b: n(p.plan.max_bots) })}</span>
              <span>{ramText(t, p.used.ram_mb)} / {ramText(t, p.plan.ram_mb)}</span>
              <StatusChip tone={p.state === 'active' ? 'ok' : p.state === 'grace' ? 'warn' : 'neutral'}>{t(p.state === 'active' ? 'Active' : p.state === 'grace' ? 'Grace period' : 'Ended')}</StatusChip>
              {p.state === 'active' && <span>{t('{n} days left', { n: n(daysLeft(p.expires_at)) })}</span>}
            </span>
          </li>
        ))}
      </ul>
    </section>
  )
}
