import { useEffect, useRef, useState } from 'react'
import { Pencil, Plus, Tag } from 'lucide-react'
import { api, type Category } from '../../../api'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Badge, Button, Card, CardHeader, DataTable, EmptyState, Field, Skeleton, Switch, TextInput, useToast, type Column } from '../../../ui'
import { adsCall, useFail, useLive } from '../shared'
import { AdsLayout } from './Layout'

const blank: Category = { id: '', title: '', description: '', rate_bps: 10000, archived: false }

export function AdsCategoriesPage() {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const data = useLive(() => adsCall(api.ads.categories()), [])
  const [edit, setEdit] = useState<Category | null>(null)
  const [isNew, setIsNew] = useState(false)
  const [rate, setRate] = useState('100')
  const [errs, setErrs] = useState<Record<string, string>>({})
  const [busy, setBusy] = useState(false)
  const panel = useRef<HTMLFormElement>(null)
  const lead = t('Kinds of bot, each with a rate: what a member sent by that kind of bot is worth relative to the sponsor’s price.')
  useEffect(() => {
    if (edit) panel.current?.scrollIntoView({ block: 'nearest' })
  }, [edit])

  const open = (c: Category, fresh = false) => {
    setEdit({ ...c })
    setIsNew(fresh)
    setErrs({})
    setRate(String(c.rate_bps / 100))
  }
  async function save() {
    if (!edit) return
    const e: Record<string, string> = {}
    if (!/^[a-z0-9][a-z0-9_-]{0,31}$/.test(edit.id)) e.id = t('Lowercase English letters, digits, - or _')
    if (!edit.title.trim()) e.title = t('This field is required')
    const r = Number(rate.replace('٫', '.'))
    if (rate.trim() === '' || !Number.isFinite(r) || r < 0 || r > 200) e.rate = t('Rate must be 0 to 200 percent.')
    setErrs(e)
    if (Object.keys(e).length) return
    setBusy(true)
    try {
      await api.adminAds.saveCategory({ ...edit, rate_bps: Math.round(r * 100) })
      toast('ok', t('Saved'))
      setEdit(null)
      data.reload()
    } catch (x) {
      fail(x)
    } finally {
      setBusy(false)
    }
  }

  if (data.loading)
    return (
      <AdsLayout lead={lead}>
        <Skeleton.List rows={4} />
      </AdsLayout>
    )
  if (data.error || !data.data) return <AdsLayout lead={lead} error={data.error ?? ''} onRetry={data.reload} />
  const items = [...data.data.items].sort((a, b) => Number(a.archived) - Number(b.archived) || a.title.localeCompare(b.title))

  const columns: Column<Category>[] = [
    {
      key: 'title',
      header: t('Category'),
      primary: true,
      cell: (c) => (
        <span className="cell-bot">
          <span>{c.title}</span>
          <code className="muted small ltr" dir="ltr">{c.id}</code>
        </span>
      ),
    },
    { key: 'rate', header: t('Rate'), status: true, cell: (c) => <Badge tone={c.archived ? 'neutral' : 'info'}>{n(c.rate_bps / 100)}{t('%')}</Badge> },
    { key: 'bots', header: t('Bots'), align: 'end', cell: (c) => <span className="num">{n(c.instances ?? 0)}</span> },
    { key: 'desc', header: t('Description'), cell: (c) => <span className="wrap">{c.description || '—'}</span> },
    { key: 'arch', header: t('Status'), hideOnCard: true, cell: (c) => (c.archived ? <Badge tone="neutral">{t('Archived')}</Badge> : <Badge tone="ok">{t('In use')}</Badge>) },
  ]

  return (
    <AdsLayout lead={lead} action={<Button icon={Plus} onClick={() => open(blank, true)}>{t('New category')}</Button>}>
      {edit && (
        <form ref={panel} className="card ads-panel" onSubmit={(e) => { e.preventDefault(); void save() }} noValidate>
          <CardHeader title={isNew ? t('New category') : t('Edit category')} />
          <div className="field-row">
            <Field label={t('Id')} hint={t('lowercase slug, e.g. cinema')} error={errs.id} required>
              <TextInput autoFocus={isNew} ltr value={edit.id} onChange={(e) => setEdit({ ...edit, id: e.target.value.toLowerCase() })} disabled={!isNew} />
            </Field>
            <Field label={t('Title')} error={errs.title} required>
              <TextInput autoFocus={!isNew} value={edit.title} onChange={(e) => setEdit({ ...edit, title: e.target.value })} />
            </Field>
          </div>
          <Field label={t('Description')} optional>
            <TextInput value={edit.description} onChange={(e) => setEdit({ ...edit, description: e.target.value })} />
          </Field>
          <Field label={t('Rate')} hint={t('Between 0 and 200. 100 = the sponsor’s full price per member; 40 = forty percent of it')} error={errs.rate} required>
            <div className="suffix">
              <TextInput ltr inputMode="decimal" value={rate} onChange={(e) => setRate(e.target.value)} />
              <span aria-hidden>{t('%')}</span>
            </div>
          </Field>
          <Switch checked={edit.archived} onChange={(v) => setEdit({ ...edit, archived: v })} label={t('Archived')} hint={t('Cannot be picked for new bots; existing ones keep it.')} />
          <div className="actions">
            <Button variant="secondary" onClick={() => setEdit(null)} disabled={busy}>{t('Cancel')}</Button>
            <Button type="submit" loading={busy}>{t('Save')}</Button>
          </div>
        </form>
      )}
      {items.length === 0 && !edit ? (
        <Card>
          <EmptyState icon={Tag} title={t('No categories yet')} action={<Button icon={Plus} onClick={() => open(blank, true)}>{t('New category')}</Button>}>
            {t('Renters pick a category for their bot; you can override it on the Instances page.')}
          </EmptyState>
        </Card>
      ) : (
        items.length > 0 && (
          <div className="admin-list">
            <DataTable
              caption={t('Bot categories')}
              rows={items}
              rowKey={(c) => c.id}
              columns={columns}
              rowClass={(c) => (c.archived ? 'row-muted' : undefined)}
              actions={(c) => <Button size="sm" variant="secondary" icon={Pencil} onClick={() => open(c)}>{t('Edit')}</Button>}
            />
          </div>
        )
      )}
    </AdsLayout>
  )
}
