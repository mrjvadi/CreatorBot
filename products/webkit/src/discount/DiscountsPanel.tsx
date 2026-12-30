import { useMemo, useState } from 'react'
import { Plus } from 'lucide-react'
import type { Call } from '../api'
import { useT } from '../i18n'
import { n } from '../lib/format'
import { useLoad } from '../lib/load'
import { Confirm, Empty, Notice, Skeleton } from '../ui'
import { createDiscountApi, type Discount } from './api'
import { DiscountForm } from './DiscountForm'
import { DiscountRow } from './DiscountRow'
import { FeatureSwitch } from './FeatureSwitch'
import { useAction } from './hooks'
import type { MoneyConfig } from './money'
import './sales.css'

/** The product's money words, and where customers type a code. */
type Props = {
  call: Call
  money: MoneyConfig
  emptyHint: string
  /** Whether this admin may switch codes on and off. */
  canSwitch: boolean
}

export function DiscountsPanel({ call, money, emptyHint, canSwitch }: Props) {
  const { t } = useT()
  const api = useMemo(() => createDiscountApi(call), [call])
  const [list, reload, set] = useLoad(() => api.list(), [api])
  const [edit, setEdit] = useState<Discount | 'new' | null>(null)
  const [del, setDel] = useState<Discount | null>(null)
  const [run, busy, error] = useAction()
  const items = list.state === 'ok' ? list.data : []
  const put = (d: Discount) => set(items.some((x) => x.id === d.id) ? items.map((x) => (x.id === d.id ? d : x)) : [d, ...items])
  const toggle = (d: Discount, enabled: boolean) => void run(async () => put(await api.save(d.id, { ...d, enabled })))
  const remove = () => {
    const d = del
    setDel(null)
    if (d) void run(async () => {
      await api.remove(d.id)
      set(items.filter((x) => x.id !== d.id))
    })
  }
  return (
    <div className="page-stack sales-kit">
      {canSwitch && <FeatureSwitch call={call} feature="discounts" />}
      <div className="toolbar">
        <button type="button" onClick={() => setEdit('new')}><Plus /> {t('New discount code')}</button>
        {list.state === 'ok' && <span className="total">{t('{n} codes', { n: n(items.length) })}</span>}
      </div>
      {list.state === 'loading' && <Skeleton rows={4} />}
      {list.state === 'error' && <Notice kind="error" retry={reload}>{t(list.error)}</Notice>}
      {error && <Notice kind="error">{t(error)}</Notice>}
      {list.state === 'ok' && items.length === 0 && <Empty title={t('No discount code yet')}><p>{t(emptyHint)}</p></Empty>}
      {items.length > 0 && (
        <section className="card pad-0">
          <div className="list">
            {items.map((d) => <DiscountRow key={d.id} d={d} money={money} busy={busy} onToggle={toggle} onEdit={setEdit} onDelete={setDel} />)}
          </div>
        </section>
      )}
      <DiscountForm api={api} money={money} open={edit !== null} code={edit === 'new' ? null : edit} onClose={() => setEdit(null)} onSaved={(d) => { put(d); setEdit(null) }} />
      <Confirm open={del !== null} title={t('Delete code {code}?', { code: del?.code ?? '' })} body={t('A code that was used stays; disable it instead.')} confirmLabel={t('Delete')} onClose={() => setDel(null)} onConfirm={remove} />
    </div>
  )
}
