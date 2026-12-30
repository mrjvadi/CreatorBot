import { useState } from 'react'
import { Check, Pencil, Save, X } from 'lucide-react'
import { archive, type GroupFix, type Kind, type ReviewGroup } from '../../../archiveApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Button, Card, Confirm, Field, Select, TextInput, useToast } from '../../../ui'
import { QualityChip, SelectChip, VariantTag } from './chips'
import { allSelected, toggleAll } from './groups'
import { ItemEdit } from './ItemEdit'
import { folderPath, reasonText } from './model'
import { SeasonGrid } from './SeasonGrid'
import { errorOf, useWrite } from './useWrite'

const yearOf = (v: string): number => Math.max(0, Math.min(2100, Math.trunc(Number(v)) || 0))

// One title waiting for an operator: its name, kind and year are edited once
// for every file; the operator picks the episodes (and qualities) to publish.
export function ReviewGroupCard({ group, onDone }: { group: ReviewGroup; onDone: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const w = useWrite()
  const [title, setTitle] = useState(group.title)
  const [kind, setKind] = useState<Kind>(group.kind)
  const [year, setYear] = useState(group.year ? String(group.year) : '')
  const [sel, setSel] = useState<Set<number>>(() => new Set(group.items.map((i) => i.id)))
  const [editing, setEditing] = useState(false)
  const [rejecting, setRejecting] = useState(false)

  const ids = group.items.map((i) => i.id)
  const chosen = ids.filter((id) => sel.has(id))
  const patch: GroupFix = { group_key: group.group_key }
  if (title.trim() !== group.title) patch.title = title.trim()
  if (kind !== group.kind) patch.kind = kind
  if (yearOf(year) !== (group.year ?? 0)) {
    if (yearOf(year) > 0) patch.year = yearOf(year)
    else patch.clear_year = true
  }
  const dirty = Object.keys(patch).length > 1
  const bad = title.trim() === ''
  const lowest = Math.min(...group.items.map((i) => i.confidence))
  const flip = (list: number[]) => setSel((s) => toggleAll(s, list))

  const finish = async (key: string, work: () => Promise<unknown>, done: string) => {
    if (await w.run(key, work)) {
      toast('ok', done)
      onDone()
    }
  }
  const save = () => finish('save', async () => { const r = await archive.fixGroup(patch); if (r.merged) toast('ok', t('The titles were merged')) }, t('The title was saved'))
  const decide = (act: 'approve' | 'reject') => finish(act, async () => {
    let key = group.group_key
    if (act === 'approve' && dirty) key = (await archive.fixGroup(patch)).group.group_key
    await (act === 'approve' ? archive.approveGroup : archive.rejectGroup)(key, chosen)
  }, act === 'approve' ? t('{n} files were published', { n: n(chosen.length) }) : t('{n} files were dropped', { n: n(chosen.length) }))

  return (
    <Card as="article" className="ar-group">
      <div className="ar-group-head">
        <div className="ar-group-fields">
          <Field label={t('Kind')}>
            <Select value={kind} onChange={(e) => setKind(e.target.value as Kind)}>
              <option value="film">{t('Film')}</option>
              <option value="series">{t('TV series')}</option>
            </Select>
          </Field>
          <Field label={t('Title')} error={bad ? t('Write the title') : null}>
            <TextInput value={title} onChange={(e) => setTitle(e.target.value)} maxLength={300} />
          </Field>
          <Field label={t('Year')}>
            <TextInput ltr type="number" inputMode="numeric" value={year} onChange={(e) => setYear(e.target.value)} />
          </Field>
        </div>
        <Button variant="secondary" icon={Save} loading={w.busy === 'save'} disabled={!dirty || bad} onClick={save}>{t('Save title')}</Button>
      </div>
      <p className="ar-path">
        <span className="muted">{t('Folder the bots will create')}</span>
        <bdi dir="auto">{folderPath({ kind, title, season: undefined }, t)}</bdi>
      </p>
      <p className="ar-why muted">{t('{n} files · lowest confidence {c}٪', { n: n(ids.length), c: n(lowest) })} · {reasonText(group.items.find((i) => i.reason)?.reason, t)}</p>
      <SeasonGrid
        items={group.items}
        chip={(it) => <SelectChip on={sel.has(it.id)} title={it.file_name} onClick={() => flip([it.id])}><QualityChip quality={it.quality} /><VariantTag variant={it.variant} /></SelectChip>}
        cellLabel={(c, text) => <SelectChip label on={allSelected(sel, c.items.map((i) => i.id))} onClick={() => flip(c.items.map((i) => i.id))}>{text}</SelectChip>}
        seasonTools={(season, list) => (
          <SelectChip tool on={allSelected(sel, list.map((i) => i.id))} onClick={() => flip(list.map((i) => i.id))}>
            {season > 0 ? t('Whole season') : t('All of these')}
          </SelectChip>
        )}
      />
      {editing && chosen.length === 1 && (
        <ItemEdit group={group} item={group.items.find((i) => i.id === chosen[0])!} onClose={() => setEditing(false)} onDone={() => { setEditing(false); onDone() }} />
      )}
      <div className="ar-group-foot">
        <Button variant="primary" icon={Check} loading={w.busy === 'approve'} disabled={bad || chosen.length === 0} onClick={() => decide('approve')}>
          {t('Approve selected ({n})', { n: n(chosen.length) })}
        </Button>
        <Button variant="secondary" onClick={() => flip(ids)}>{allSelected(sel, ids) ? t('Clear selection') : t('Select all')}</Button>
        <Button variant="ghost" icon={Pencil} disabled={chosen.length !== 1 || editing} onClick={() => setEditing(true)}>{t('Edit this file')}</Button>
        <Button variant="ghost" icon={X} disabled={chosen.length === 0} onClick={() => setRejecting(true)}>{t('Reject selected')}</Button>
        <span className="muted ar-pick">{t('{a} of {b} chosen', { a: n(chosen.length), b: n(ids.length) })}</span>
      </div>
      {(['approve', 'save', 'reject'] as const).map((k) => errorOf(w.error, k) && <p key={k} className="ar-err" role="alert">{errorOf(w.error, k)}</p>)}
      <Confirm open={rejecting} title={t('Drop these files?')} consequence={t('They will not enter the catalog. The posts stay in the source channel.')} confirmLabel={t('Reject')} busy={w.busy === 'reject'}
        onConfirm={async () => { await decide('reject'); setRejecting(false) }} onClose={() => setRejecting(false)} />
    </Card>
  )
}
