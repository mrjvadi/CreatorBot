import { useEffect, useState, type FormEvent } from 'react'
import { ChevronLeft, ChevronRight, History } from 'lucide-react'
import { accessApi, type AuditEntry } from '../../../accessApi'
import { ACTIONS } from '../../../auditLabels'
import { changes, outcome, target } from '../../../auditText'
import { useT } from '../../../i18n'
import { Link } from '../../../lib'
import { Badge, Button, DataTable, DateText, EmptyState, ErrorState, Field, PageHeader, Select, Skeleton, TextInput, type Column } from '../../../ui'
import { usePeriod } from '../finance/shared'
import { useHashQuery, useLive, usePageSize } from '../shared'
import '../../../styles/pages/admin.css'
import '../../../styles/pages/access.css'

export function AuditPage() {
  const { t } = useT()
  const [qs, setQs] = useHashQuery()
  const { range, picker } = usePeriod('all')
  const actor = qs.get('actor') ?? ''
  const action = qs.get('action') ?? ''
  const limit = usePageSize()
  const key = JSON.stringify([range, actor, action, limit])
  const [cursors, setCursors] = useState<number[]>([])
  useEffect(() => setCursors([]), [key])
  const before = cursors[cursors.length - 1] ?? 0
  const list = useLive(() => accessApi.audit({ ...range, actor, action, before }), [key, before])
  const [who, setWho] = useState(actor)
  useEffect(() => setWho(actor), [actor])
  const name = (a: string) => t(ACTIONS[a] ?? 'Other action')

  const submit = (e: FormEvent) => {
    e.preventDefault()
    setQs({ actor: who.trim() || null })
  }
  const columns: Column<AuditEntry>[] = [
    { key: 'action', primary: true, header: t('Kind of action'), cell: (x) => <span className="acc-action">{name(x.action)}</span> },
    { key: 'outcome', header: t('Outcome'), cell: (x) => <Result x={x} /> },
    { key: 'actor', header: t('Who (user id)'), nowrap: true, cell: (x) => <Link to={`/admin/users/${x.actor.replace(/^user:/, '')}`}><bdi className="mono">{x.actor.replace(/^user:/, '')}</bdi></Link> },
    { key: 'target', header: t('Acted on'), cell: (x) => <Acted x={x} /> },
    { key: 'change', header: t('What changed'), cell: (x) => <Changes x={x} /> },
    { key: 'time', header: t('Time'), nowrap: true, cell: (x) => <DateText iso={x.at} style="datetime" /> },
  ]
  return (
    <>
      <PageHeader title={t('Admin actions')} lead={t('Who did what, on what, and when. Lines are never changed or deleted.')} />
      {picker}
      <form className="acc-filters" onSubmit={submit}>
        <Field label={t('Who (user id)')}>
          <TextInput ltr inputMode="numeric" value={who} onChange={(e) => setWho(e.target.value)} />
        </Field>
        <Field label={t('Kind of action')}>
          <Select value={action} onChange={(e) => setQs({ action: e.target.value || null })}>
            <option value="">{t('All actions')}</option>
            {(list.data?.actions ?? []).map((a) => <option key={a} value={a}>{name(a)}</option>)}
          </Select>
        </Field>
        <Button type="submit" size="sm">{t('Apply filters')}</Button>
      </form>
      {list.loading ? (
        <Skeleton.List rows={6} />
      ) : !list.data ? (
        <ErrorState error={list.error} onRetry={list.reload} />
      ) : (
        <div className="admin-list" aria-busy={list.refreshing || undefined}>
          <DataTable<AuditEntry>
            caption={t('Admin actions')}
            rows={list.data.items}
            rowKey={(x) => String(x.id)}
            rowClass={(x) => (outcome(x, t).tone === 'danger' ? 'acc-bad' : undefined)}
            columns={columns}
            empty={<EmptyState icon={History} title={t('Nothing is recorded for this filter.')} />}
            footer={(cursors.length > 0 || !!list.data.next_before) && (
              <nav className="pager" aria-label={t('Admin actions')}>
                <Button size="sm" variant="secondary" icon={ChevronRight} disabled={!cursors.length} onClick={() => setCursors(cursors.slice(0, -1))}>{t('Newer entries')}</Button>
                <Button size="sm" variant="secondary" icon={ChevronLeft} disabled={!list.data.next_before} onClick={() => setCursors([...cursors, list.data!.next_before!])}>{t('Older entries')}</Button>
              </nav>
            )}
          />
        </div>
      )}
    </>
  )
}

function Result({ x }: { x: AuditEntry }) {
  const { t } = useT()
  const o = outcome(x, t)
  return (
    <span className="acc-result">
      <Badge tone={o.tone}>{o.label}</Badge>
      {o.why && <span className="muted small">{o.why}</span>}
    </span>
  )
}

function Acted({ x }: { x: AuditEntry }) {
  const { t } = useT()
  const at = target(x, t)
  if (!at) return <span className="muted">—</span>
  return at.to ? <Link to={at.to}>{at.label}</Link> : <span>{at.label}</span>
}

function Changes({ x }: { x: AuditEntry }) {
  const { t } = useT()
  return (
    <span className="acc-change">
      {changes(x, t).map((line) => <span key={line}>{line}</span>)}
      <details>
        <summary>{t('Technical details')}</summary>
        <code className="ltr" dir="ltr">{JSON.stringify({ action: x.action, target: x.target, before: x.before, after: x.after })}</code>
      </details>
    </span>
  )
}
