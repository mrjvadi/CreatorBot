import { useState } from 'react'
import { Plus, Tag } from 'lucide-react'
import { type TgTag, type TgTagRef } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { Button, Dialog, LinkButton, NavTabs } from '../../ui'
import '../../styles/pages/tg-accounts.css'

// Small pieces shared by the accounts list, the tag pages and the add dialog.

// TgTabs: «Accounts | Tags» on both list pages (two routes, so the tab is a link).
export function TgTabs({ current }: { current: 'accounts' | 'tags' }) {
  const { t } = useT()
  return (
    <div className="tg-tabs">
      <NavTabs
        label={t('Telegram accounts')}
        items={[
          { to: '/admin/tg-accounts', label: t('Accounts'), active: current === 'accounts' },
          { to: '/admin/tg-tags', label: t('Tags'), active: current === 'tags' },
        ]}
      />
    </div>
  )
}

// TagChips: the tags an account carries; each links to its tag page.
export function TagChips({ tags, max = 4 }: { tags?: TgTagRef[]; max?: number }) {
  const { t } = useT()
  if (!tags || tags.length === 0) return null
  const shown = tags.slice(0, max)
  return (
    <ul className="tg-tagrow" aria-label={t('Tags')}>
      {shown.map((x) => (
        <li key={x.id}>
          <a className="tg-tag" href={'#/admin/tg-tags/' + x.id} onClick={(e) => e.stopPropagation()}>
            <Tag aria-hidden />
            <span>{x.name}</span>
          </a>
        </li>
      ))}
      {tags.length > max && <li><span className="tg-tag is-more" title={tags.slice(max).map((x) => x.name).join('، ')}>+{n(tags.length - max)}</span></li>}
    </ul>
  )
}

// TagChecklist: pick several tags (add dialog, bulk dialog).
export function TagChecklist({ tags, value, onChange, counts }: { tags: TgTag[]; value: string[]; onChange: (v: string[]) => void; counts?: Record<string, number> }) {
  const { t } = useT()
  return (
    <ul className="tg-checklist" aria-label={t('Tags')}>
      {tags.map((x) => {
        const on = value.includes(x.id)
        return (
          <li key={x.id}>
            <label className={'tg-pick' + (on ? ' is-on' : '')}>
              <input type="checkbox" checked={on} onChange={() => onChange(on ? value.filter((i) => i !== x.id) : [...value, x.id])} />
              <span className="tg-pick-name">{x.name}</span>
              <span className="muted small">{counts ? t('{n} of the selected', { n: n(counts[x.id] ?? 0) }) : t('{n} accounts', { n: n(x.accounts.length) })}</span>
            </label>
          </li>
        )
      })}
    </ul>
  )
}

// BulkTagDialog: add or remove tags on the selected accounts.
export function BulkTagDialog({ mode, tags, selected, accountTags, onClose, onConfirm }: { mode: 'add' | 'remove'; tags: TgTag[]; selected: string[]; accountTags: Record<string, string[]>; onClose: () => void; onConfirm: (ids: string[]) => Promise<void> }) {
  const { t } = useT()
  const [pick, setPick] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const counts: Record<string, number> = {}
  for (const a of selected) for (const id of accountTags[a] ?? []) counts[id] = (counts[id] ?? 0) + 1
  const list = mode === 'remove' ? tags.filter((x) => (counts[x.id] ?? 0) > 0) : tags
  async function go() {
    setBusy(true)
    try {
      await onConfirm(pick)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={mode === 'add' ? t('Add a tag to {n} accounts', { n: n(selected.length) }) : t('Remove a tag from {n} accounts', { n: n(selected.length) })}
      icon={Tag}
      actions={
        <>
          <button type="button" data-ui="btn" className="btn btn-secondary" onClick={onClose}>{t('Cancel')}</button>
          <Button variant={mode === 'add' ? 'primary' : 'danger-solid'} loading={busy} disabled={pick.length === 0} onClick={() => void go()}>
            {mode === 'add' ? t('Add the tag') : t('Remove the tag')}
          </Button>
        </>
      }
    >
      <div className="stack-sm">
        {list.length === 0 ? (
          <>
            <p className="tg-empty">{mode === 'add' ? t('There is no tag yet. Create one first.') : t('None of the selected accounts has a tag.')}</p>
            {mode === 'add' && <div><LinkButton to="/admin/tg-tags/new" variant="secondary" icon={Plus}>{t('Create a tag')}</LinkButton></div>}
          </>
        ) : (
          <>
            <TagChecklist tags={list} value={pick} onChange={setPick} counts={mode === 'remove' ? counts : undefined} />
            <p className="muted small">{mode === 'add' ? t('Each account gets the permissions of the tag at once, and joins the tag’s groups one by one.') : t('The accounts lose the permissions that came from the tag. They do not leave the groups they joined.')}</p>
          </>
        )}
      </div>
    </Dialog>
  )
}
