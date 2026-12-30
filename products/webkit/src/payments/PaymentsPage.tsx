// «Payments»: what needs the owner first, the rest behind filters and search.
import { useState, type FormEvent } from 'react'
import { ReceiptText, Search as SearchIcon, X } from 'lucide-react'
import type { Call } from '../api'
import { digits } from '../discount/money'
import { useT } from '../i18n'
import { useLoad } from '../lib'
import { Chip, Notice, PageHead } from '../ui'
import { createPayApi, type Payment, type PayPerms } from './api'
import { Paged } from './Paged'
import { PaymentDialog, type PaymentExtra } from './PaymentDialog'
import { PaymentRow } from './PaymentRow'
import { FILTERS, queries, type Filter, type Search } from './query'
import { usePaged } from './usePaged'
import './pay.css'

export type PaymentsPageProps = {
  call: Call
  perms: PayPerms
  /** The picture of a card receipt: the product serves the Telegram file. */
  receiptSrc?: (payment: Payment) => string
  /** The product's own actions on an opened payment. */
  extra?: PaymentExtra
  base?: string
}

export function PaymentsPage({ call, perms, receiptSrc, extra, base }: PaymentsPageProps) {
  const { t } = useT()
  if (!perms.view) return <Notice kind="warn">{t('You may not see this page.')}</Notice>
  return <Payments call={call} perms={perms} receiptSrc={receiptSrc} extra={extra} base={base} />
}

function Payments({ call, perms, receiptSrc, extra, base }: PaymentsPageProps) {
  const { t } = useT()
  const api = createPayApi(call, base)
  const [filter, setFilter] = useState<Filter>('attention')
  const [search, setSearch] = useState<Search>({ by: 'code', text: '' })
  const [opened, setOpened] = useState<Payment | null>(null)
  const [kinds] = useLoad(() => api.overview().then((o) => new Set(o.kinds.filter((k) => k.online).map((k) => k.kind))), [])
  const list = usePaged<Payment>(
    queries(filter, search).map((q) => (before?: number) => api.payments({ ...q, before })),
    filter + search.by + search.text,
  )
  return (
    <div className="page-stack">
      <PageHead title={t('Payments')} sub={t('Check receipts, held payments and history.')} />
      <SearchForm search={search} onSearch={setSearch} />
      {!search.text && (
        <div className="chips" role="group" aria-label={t('Filter')}>
          {FILTERS.map((f) => (
            <Chip key={f.key} pressed={f.key === filter} onClick={() => setFilter(f.key)}>
              {t(f.label)}
            </Chip>
          ))}
        </div>
      )}
      <Paged list={list} count={list.rows.length} empty={emptyOf(filter, search, t)}>
        {list.rows.map((p) => (
          <PaymentRow key={p.id} payment={p} onOpen={() => setOpened(p)} />
        ))}
      </Paged>
      {opened && (
        <PaymentDialog
          api={api}
          id={opened.id}
          code={opened.code}
          canReview={perms.review}
          online={kinds.state === 'ok' && kinds.data.has(opened.kind)}
          receiptSrc={receiptSrc}
          extra={extra}
          onChanged={list.replace}
          onClose={() => setOpened(null)}
        />
      )}
    </div>
  )
}

function emptyOf(filter: Filter, search: Search, t: (k: string) => string) {
  if (search.text) return { title: t('Nothing found'), text: t('Check the tracking code or the Telegram ID.'), icon: SearchIcon }
  if (filter === 'attention') return { title: t('Nothing waits for you'), text: t('Receipts and held payments appear here.'), icon: ReceiptText }
  return { title: t('No payment here'), text: t('Payments of this kind appear here.'), icon: ReceiptText }
}

function SearchForm({ search, onSearch }: { search: Search; onSearch: (s: Search) => void }) {
  const { t } = useT()
  const [by, setBy] = useState<Search['by']>(search.by)
  const [text, setText] = useState(search.text)
  const submit = (e: FormEvent) => {
    e.preventDefault()
    onSearch({ by, text: text.trim() })
  }
  const clear = () => {
    setText('')
    onSearch({ by, text: '' })
  }
  return (
    <form className="pay-search" onSubmit={submit} role="search">
      <select aria-label={t('Search by')} value={by} onChange={(e) => setBy(e.target.value === 'user' ? 'user' : 'code')}>
        <option value="code">{t('Tracking code')}</option>
        <option value="user">{t('Telegram ID')}</option>
      </select>
      <input
        dir="ltr"
        aria-label={by === 'code' ? t('Tracking code') : t('Telegram ID')}
        placeholder={by === 'code' ? t('Tracking code') : t('Telegram ID')}
        inputMode={by === 'user' ? 'numeric' : 'text'}
        value={text}
        onChange={(e) => setText(by === 'user' ? digits(e.target.value) : e.target.value)}
      />
      <button type="submit" className="secondary icon" aria-label={t('Search')}>
        <SearchIcon aria-hidden />
      </button>
      {search.text && (
        <button type="button" className="ghost icon" aria-label={t('Clear the search')} onClick={clear}>
          <X aria-hidden />
        </button>
      )}
    </form>
  )
}
