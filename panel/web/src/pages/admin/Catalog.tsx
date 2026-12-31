import { useId, useState, type FormEvent } from 'react'
import { Clock, Eye, EyeOff, Layers, Package, Plus, Tag, Users } from 'lucide-react'
import { adminCatalog, newIntent, type AdminCatalogProduct } from '../../api'
import { useT } from '../../i18n'
import { describe, Link, n, toMinor, useLoad } from '../../lib'
import { Button, Dialog, EmptyState, ErrorState, Field, Notice, PageHeader, Select, Skeleton, StatusChip, Switch, TextInput, useErrorText } from '../../ui'
import { Fact, PackagePlansSection, PlanCard, PlanPreview, TagInput, Where } from './PackagePlans'
import '../../styles/pages/admin-catalog.css'

type Visibility = { id: string; kind: 'product' | 'plan' | 'package_plan'; title: string; archived: boolean }

export function AdminCatalogPage() {
  const { t } = useT()
  const [list, reload] = useLoad(adminCatalog.list, [])
  const [selected, setSelected] = useState<AdminCatalogProduct | null>(null)
  const [visibility, setVisibility] = useState<Visibility | null>(null)
  const [creatingPackage, setCreatingPackage] = useState(false)
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')
  const [error, setError] = useState('')
  const errorText = useErrorText()

  async function changeVisibility() {
    if (!visibility || busy) return
    setBusy(true)
    setError('')
    try {
      await adminCatalog.visibility(visibility.kind, visibility.id, visibility.archived)
      setVisibility(null)
      setMessage(t('Store visibility saved'))
      reload()
    } catch (e) {
      setError(errorText(describe(e)))
    } finally {
      setBusy(false)
    }
  }
  const ask = (v: Visibility) => { setError(''); setVisibility(v) }

  const products = list.state === 'ok' ? list.data.items : []
  const planCount = products.reduce((a, p) => a + p.plans.length, 0)
  const hiddenCount = products.reduce((a, p) => a + p.plans.filter((x) => x.archived).length, 0)

  return <>
    <PageHeader title={t('Products and plans')} lead={t('Set up rental plans and choose what appears in the store.')}
      action={<Button icon={Plus} onClick={() => setCreatingPackage(true)}>{t('Add a package')}</Button>} />
    {message && <Notice tone="ok" onDismiss={() => setMessage('')}>{message}</Notice>}
    {list.state === 'loading' && <Skeleton.Page />}
    {list.state === 'error' && <ErrorState error={list.error} onRetry={reload} />}
    {list.state === 'ok' && (products.length === 0
      ? <EmptyState icon={Package} title={t('No products registered')} />
      : <div className="cat-page">
        <p className="cat-summary" aria-label={t('Summary')}>
          <StatusChip tone="info" icon={Package}>{t('{n} products', { n: n(products.length) })}</StatusChip>
          <StatusChip tone="neutral" icon={Layers}>{t('{n} rental plans', { n: n(planCount) })}</StatusChip>
          {hiddenCount > 0 && <StatusChip tone="neutral" icon={EyeOff}>{t('{n} hidden', { n: n(hiddenCount) })}</StatusChip>}
        </p>
        {products.map((product) => (
          <section key={product.id} className={'cat-product' + (product.archived ? ' is-hidden' : '')} aria-labelledby={'cp-' + product.id}>
            <header className="cat-product-head">
              <div className="cat-product-title">
                <h2 id={'cp-' + product.id}>{product.title}{product.archived && <StatusChip tone="neutral" icon={EyeOff}>{t('Hidden from store')}</StatusChip>}</h2>
                {product.description && <p>{product.description}</p>}
              </div>
              <div className="cat-product-actions">
                <Button variant="ghost" icon={product.archived ? Eye : EyeOff} onClick={() => ask({ ...product, kind: 'product', archived: !product.archived })}>
                  {t(product.archived ? 'Show in store' : 'Hide from store')}
                </Button>
                <Button variant="secondary" icon={Plus} disabled={!product.versions.length} onClick={() => setSelected(product)}>{t('Add rental plan')}</Button>
              </div>
            </header>
            {!product.versions.length && <Notice tone="warn">{t('A released version is required to add a plan.')} <Link to="/admin/versions">{t('Updates and versions')}</Link></Notice>}
            {product.plans.length > 0 ? <div className="cat-plans">
              {product.plans.map((plan) => (
                <PlanCard key={plan.id} title={plan.title} free={plan.free} price={plan.price} termDays={plan.term_days} hidden={!!plan.archived}
                  facts={<>
                    <Fact icon={Tag}><bdi dir="ltr">{plan.version}</bdi></Fact>
                    {plan.max_per_user ? <Fact icon={Users}>{t('At most {n} per customer', { n: n(plan.max_per_user) })}</Fact> : null}
                  </>}
                  where={<Where tags={plan.server_tags} free={plan.free_slots} total={plan.total_slots} none={plan.no_server} />}
                  onToggle={() => ask({ ...plan, kind: 'plan', archived: !plan.archived })} />
              ))}
            </div> : <p className="cat-none">{t('This product has no rental plans yet.')}</p>}
          </section>
        ))}
      </div>)}
    {list.state === 'ok' && <PackagePlansSection products={products} creating={creatingPackage} setCreating={setCreatingPackage} />}
    {selected && <NewPlan product={selected} close={() => setSelected(null)} saved={() => {
      setSelected(null)
      setMessage(t('Rental plan added'))
      reload()
    }} />}
    {visibility && <Dialog open title={visibility.title} onClose={() => { if (!busy) setVisibility(null) }} actions={
      <>
        <Button variant="ghost" disabled={busy} onClick={() => setVisibility(null)}>{t('Cancel')}</Button>
        <Button loading={busy} onClick={() => void changeVisibility()}>{t(visibility.archived ? 'Hide from store' : 'Show in store')}</Button>
      </>
    }>
      <p>{t(visibility.archived ? 'New customers will no longer see this offer. Existing subscriptions stay active.' : 'Make this offer available to new customers.')}</p>
      {error && <Notice tone="error">{error}</Notice>}
    </Dialog>}
  </>
}

function NewPlan({ product, close, saved }: { product: AdminCatalogProduct; close: () => void; saved: () => void }) {
  const { t } = useT()
  const formId = useId()
  const [key] = useState(newIntent)
  const [v, setV] = useState({ title: '', version: product.versions[0]?.id ?? '', free: true, price: '', days: '30', grace: '0', domains: '', per: '', traffic: '', renewable: true })
  const set = (k: keyof typeof v, x: string | boolean) => setV((o) => ({ ...o, [k]: x }))
  const [tags, setTags] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const errorText = useErrorText()

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy) return
    const price = v.free ? 0 : toMinor(v.price)
    if (v.traffic === '' || Number(v.traffic) < 0) {
      setError(t('Enter the plan traffic in GB.'))
      return
    }
    if (price === null || (!v.free && price <= 0)) {
      setError(t('Enter a positive price in TON.'))
      return
    }
    setError('')
    setBusy(true)
    try {
      await adminCatalog.createPlan({
        key, product: product.id, version: v.version,
        title: v.title.trim(), free: v.free, price_minor: price,
        term_days: Number(v.days), grace_days: Number(v.grace),
        renewable: v.renewable, max_domains: v.domains === '' ? null : Number(v.domains),
        traffic_bytes: Math.round(Number(v.traffic) * 1e9), server_tags: tags, ...(v.per ? { max_per_user: Number(v.per) } : {}),
      })
      saved()
    } catch (e) {
      setError(errorText(describe(e)))
    } finally {
      setBusy(false)
    }
  }
  const verName = product.versions.find((x) => x.id === v.version)?.version
  const facts = <>
    {verName && <Fact icon={Tag}><bdi dir="ltr">{verName}</bdi></Fact>}
    <Fact icon={Clock}>{v.renewable ? t('Renewable') : t('One term only')}</Fact>
    {v.per ? <Fact icon={Users}>{t('At most {n} per customer', { n: n(Number(v.per)) })}</Fact> : null}
  </>

  return <Dialog open title={t('Add rental plan')} onClose={() => { if (!busy) close() }} actions={
    <>
      <Button variant="ghost" disabled={busy} onClick={close}>{t('Cancel')}</Button>
      <Button type="submit" form={formId} loading={busy}>{t('Save')}</Button>
    </>
  }>
    <div className="cat-dialog">
      <form id={formId} onSubmit={(event) => void submit(event)} className="cat-form">
        <fieldset disabled={busy} className="cat-group">
          <legend>{t('Basics')}</legend>
          <Field label={t('Plan name')} required><TextInput required maxLength={100} value={v.title} onChange={(e) => set('title', e.target.value)} /></Field>
          <div className="cat-cols">
            <Field label={t('Version')} required>
              <Select required value={v.version} onChange={(e) => set('version', e.target.value)}>{product.versions.map(x => <option value={x.id} key={x.id}>{x.version}</option>)}</Select>
            </Field>
            <Field label={t('Rental type')}>
              <Select value={v.free ? 'free' : 'paid'} onChange={event => set('free', event.target.value === 'free')}>
                <option value="free">{t('Free')}</option>
                <option value="paid">{t('Paid rental')}</option>
              </Select>
            </Field>
          </div>
          {!v.free && <Field label={t('Price in TON')} required><TextInput inputMode="decimal" dir="ltr" required value={v.price} onChange={(e) => set('price', e.target.value)} /></Field>}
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
            <Field label={t('Custom domain limit')} hint={t('Leave empty to use the platform default.')}><TextInput type="number" min={0} max={2147483647} value={v.domains} onChange={(e) => set('domains', e.target.value)} /></Field>
            <Field label={t('At most per customer')} hint={t('Leave empty for no limit.')}><TextInput type="number" min={1} max={1000} value={v.per} onChange={(e) => set('per', e.target.value)} /></Field>
            <Field label={t('Plan traffic in GB')} required hint={t('Added to the customer account traffic balance when this plan is bought or renewed.')}><TextInput type="number" min={0} step="any" required value={v.traffic} onChange={(e) => set('traffic', e.target.value)} /></Field>
          </div>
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
}
