import { useEffect, useState, type FormEvent } from 'react'
import { ChevronLeft, ChevronRight, Download, ReceiptText } from 'lucide-react'
import { financeApi, type Ledger, type LedgerRow } from '../../../financeApi'
import { useT } from '../../../i18n'
import { amount, n } from '../../../lib'
import { Button, CopyField, DataTable, DateText, Dialog, EmptyState, ErrorState, Field, MoneyText, PageHeader, Select, Skeleton, TextInput, type Column } from '../../../ui'
import { useHashQuery, useLive, usePageSize } from '../shared'
import { Refunds } from './Refund'
import { useAccount, usePeriod, useReason } from './shared'

const FIELDS = ['reason', 'user', 'min', 'max'] as const
type Draft = Record<(typeof FIELDS)[number], string>

export function FinanceLedgerPage() {
  const { t } = useT()
  const [qs, setQs] = useHashQuery()
  const { range, picker } = usePeriod('all')
  const applied = Object.fromEntries(FIELDS.map((k) => [k, qs.get(k) ?? ''])) as Draft
  const filters = { ...range, ...applied }
  const key = JSON.stringify(filters)
  const limit = usePageSize()
  // The ledger is paged by cursor: the stack holds the cursor of every page
  // passed, so «newer» can go back.
  const [cursors, setCursors] = useState<number[]>([])
  useEffect(() => setCursors([]), [key, limit])
  const before = cursors[cursors.length - 1] ?? 0
  const list = useLive(() => financeApi.ledger(filters, before, limit), [key, before, limit])
  const [open, setOpen] = useState<string | null>(qs.get('tx'))

  return (
    <>
      <PageHeader title={t('Ledger')} lead={t('All amounts are in TON.')} />
      {picker}
      <FilterForm applied={applied} reasons={list.data?.reasons ?? []} onApply={(d) => setQs(Object.fromEntries(FIELDS.map((k) => [k, d[k].trim() || null])))} />
      {list.loading ? (
        <Skeleton.List rows={6} />
      ) : !list.data ? (
        <ErrorState error={list.error} onRetry={list.reload} />
      ) : (
        <Rows
          data={list.data}
          busy={list.refreshing}
          onOpen={setOpen}
          csv={financeApi.ledgerCsv(filters)}
          onNewer={cursors.length ? () => setCursors(cursors.slice(0, -1)) : undefined}
          onOlder={list.data.next_before ? () => setCursors([...cursors, list.data!.next_before!]) : undefined}
        />
      )}
      {open && <TxDialog id={open} onClose={() => setOpen(null)} />}
    </>
  )
}

function FilterForm({ applied, reasons, onApply }: { applied: Draft; reasons: string[]; onApply: (d: Draft) => void }) {
  const { t } = useT()
  const reason = useReason()
  const [d, setD] = useState<Draft>(applied)
  const key = JSON.stringify(applied)
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => setD(applied), [key])
  const set = (k: keyof Draft) => (e: { target: { value: string } }) => setD({ ...d, [k]: e.target.value })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    onApply(d)
  }
  return (
    <form className="fin-filters" onSubmit={submit}>
      <Field label={t('Type')}>
        <Select value={d.reason} onChange={(e) => onApply({ ...d, reason: e.target.value })}>
          <option value="">{t('All types')}</option>
          {reasons.map((r) => (
            <option key={r} value={r}>
              {reason(r)}
            </option>
          ))}
        </Select>
      </Field>
      <Field label={t('User id')}>
        <TextInput ltr inputMode="numeric" value={d.user} onChange={set('user')} />
      </Field>
      <Field label={t('Minimum (TON)')}>
        <TextInput ltr inputMode="decimal" value={d.min} onChange={set('min')} />
      </Field>
      <Field label={t('Maximum (TON)')}>
        <TextInput ltr inputMode="decimal" value={d.max} onChange={set('max')} />
      </Field>
      <div className="fin-filter-actions">
        <Button type="submit" size="sm">
          {t('Apply filters')}
        </Button>
        {FIELDS.some((k) => applied[k]) && (
          <Button size="sm" variant="secondary" onClick={() => onApply({ reason: '', user: '', min: '', max: '' })}>
            {t('Clear filters')}
          </Button>
        )}
      </div>
    </form>
  )
}

function Rows({ data, busy, onOpen, csv, onNewer, onOlder }: { data: Ledger; busy: boolean; onOpen: (id: string) => void; csv: string; onNewer?: () => void; onOlder?: () => void }) {
  const { t } = useT()
  const reason = useReason()
  const account = useAccount()
  const names = (ids: string[]) => <span className="fin-accounts">{ids.map(account).join('، ')}</span>
  const columns: Column<LedgerRow>[] = [
    { key: 'amount', header: t('Amount'), primary: true, nowrap: true, cell: (x) => <MoneyText minor={x.amount.minor} asset={x.amount.asset} /> },
    { key: 'type', header: t('Type'), status: true, cell: (x) => <span className="fin-type">{reason(x.reason)}</span> },
    { key: 'from', header: t('Paid by'), cell: (x) => names(x.from) },
    { key: 'to', header: t('Paid to'), cell: (x) => names(x.to) },
    { key: 'time', header: t('Time'), nowrap: true, cell: (x) => <DateText iso={x.at} style="datetime" /> },
  ]
  return (
    <div className="admin-list" aria-busy={busy || undefined}>
      <DataTable
        caption={t('Ledger transactions')}
        rows={data.items}
        rowKey={(x) => x.transaction_id}
        columns={columns}
        actions={(x) => (
          <Button size="sm" variant="secondary" onClick={() => onOpen(x.transaction_id)}>
            {t('Details')}
          </Button>
        )}
        toolbar={
          <>
            <span className="fin-sum" role="status" aria-live="polite">
              {t('{n} transactions, {sum} TON in total', { n: n(data.count), sum: amount(data.sum.minor) })}
            </span>
            <a className="btn btn-secondary btn-sm fin-csv" href={csv} download>
              <Download aria-hidden /> {t('Download CSV')}
            </a>
          </>
        }
        empty={<EmptyState icon={ReceiptText} title={t('No transaction matches.')} />}
        footer={
          (onNewer || onOlder) && (
            <nav className="pager" aria-label={t('Ledger transactions')}>
              <Button size="sm" variant="secondary" icon={ChevronRight} disabled={!onNewer} onClick={onNewer}>
                {t('Newer transactions')}
              </Button>
              <Button size="sm" variant="secondary" icon={ChevronLeft} disabled={!onOlder} onClick={onOlder}>
                {t('Older transactions')}
              </Button>
            </nav>
          )
        }
      />
    </div>
  )
}

function TxDialog({ id, onClose }: { id: string; onClose: () => void }) {
  const { t } = useT()
  const reason = useReason()
  const account = useAccount()
  const q = useLive(() => financeApi.tx(id), [id])
  return (
    <Dialog open onClose={onClose} title={t('Transaction details')} actions={<Button variant="secondary" onClick={onClose}>{t('Close')}</Button>}>
      {q.loading ? (
        <Skeleton.List rows={3} />
      ) : !q.data ? (
        <ErrorState error={q.error} onRetry={q.reload} />
      ) : (
        <div className="stack fin-tx">
          <p>
            <strong>{reason(q.data.reason)}</strong> · <DateText iso={q.data.at} style="datetime" />
          </p>
          <ul>
            {q.data.sides.map((s) => (
              <li key={s.seq}>
                <span className="fin-tx-name">
                  {account(s.account)}
                  <code className="ltr muted" dir="ltr">{s.account}</code>
                </span>
                <dl>
                  <div>
                    <dt>{t('Change')}</dt>
                    <dd className={s.amount.minor < 0 ? 'fin-out' : 'fin-in'}><MoneyText minor={s.amount.minor} asset={s.amount.asset} /></dd>
                  </div>
                  <div>
                    <dt>{t('Balance after the change')}</dt>
                    <dd><MoneyText minor={s.balance_after.minor} asset={s.balance_after.asset} /></dd>
                  </div>
                </dl>
              </li>
            ))}
          </ul>
          <CopyField label={t('Ledger reference')} value={q.data.reference} />
          <CopyField label={t('Transaction')} value={q.data.transaction_id} />
          <Refunds tx={q.data} onDone={q.reload} />
        </div>
      )}
    </Dialog>
  )
}
