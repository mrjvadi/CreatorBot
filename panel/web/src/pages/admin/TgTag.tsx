import { useEffect, useRef, useState } from 'react'
import { Check, CircleHelp, Clock, Plus, RotateCw, Trash2, TriangleAlert, Users, X } from 'lucide-react'
import { ApiError, tgAccounts, tgTags, type TgAccount, type TgJoinState, type TgPolicy, type TgTag, type TgTagGroup, type TgTagGroupInfo } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { Button, Card, CardHeader, Confirm, DateText, Dialog, EmptyState, ErrorState, Field, IconButton, Notice, PageHeader, Select, Skeleton, StatusChip, TextInput, useToast, type Tone } from '../../ui'
import { useFail, useLive } from './shared'
import { TG_OFF } from './TgAccounts'
import { PolicyFields } from './TgPolicyEditor'
import '../../styles/pages/admin.css'
import '../../styles/pages/tg-accounts.css'

// One tag: name, the policy it gives, the groups its accounts join by
// themselves, and the accounts that carry it (design: tgagent/TAGS.md).

type DraftGroup = { chat: string; title: string; inviter: string }
type Draft = { name: string; policy: TgPolicy; groups: DraftGroup[] }

const EMPTY_POLICY: TgPolicy = { write_allow: [], callers: [], max_new_recipients_per_day: 0, flood_wait_cap_seconds: 0 }
const EMPTY: Draft = { name: '', policy: EMPTY_POLICY, groups: [] }
const CHAT_RE = /^-\d{1,16}$/
const MAX_GROUPS = 20

const toDraft = (x: TgTag): Draft => ({
  name: x.name,
  policy: { ...x.policy, write_allow: [...x.policy.write_allow], callers: [...x.policy.callers] },
  groups: x.groups.map((g) => ({ chat: String(g.chat_id), title: g.title ?? '', inviter: g.inviter })),
})

// The reasons of a failed or waiting join, as sentences.
export function reasonText(reason: string | undefined, t: (k: string) => string): string {
  switch (reason) {
    case undefined:
    case '':
      return ''
    case 'inviter_missing': return t('The inviting account was removed.')
    case 'inviter_not_logged_in': return t('The inviting account is not logged in.')
    case 'inviter_unreachable': return t('Could not connect as the inviting account.')
    case 'inviter_not_admin': return t('The inviting account is not an admin of this group.')
    case 'inviter_no_invite_right': return t('The inviting account has no right to invite in this group.')
    case 'chat_not_found': return t('The inviting account cannot find this group. Check the number.')
    case 'invite_failed': return t('Telegram did not create the invite link.')
    case 'invite_expired': return t('The invite link was no longer valid.')
    case 'account_not_logged_in': return t('This account is not logged in yet.')
    case 'account_unreachable': return t('Could not connect to this account.')
    case 'join_failed': return t('Joining failed.')
    case 'flood_wait': return t('Telegram asked to wait; it will try again later.')
    case 'banned': return t('This account is banned from the group.')
    case 'too_many_chats': return t('This account is already in too many chats.')
    case 'group_full': return t('The group is full.')
    case 'approval_required': return t('The group requires admin approval to join.')
    case 'internal': return t('Something went wrong inside. Try again.')
    default: return t('It did not work.')
  }
}

function JoinChip({ m }: { m: TgJoinState }) {
  const { t } = useT()
  const map: Record<string, { tone: Tone; label: string; icon?: typeof Check }> = {
    joined: { tone: 'ok', label: t('Joined'), icon: Check },
    inviter: { tone: 'info', label: t('Inviter'), icon: Check },
    queued: { tone: 'warn', label: t('In queue'), icon: Clock },
    failed: { tone: 'danger', label: t('Failed'), icon: TriangleAlert },
  }
  const x = map[m.status] ?? { tone: 'neutral' as Tone, label: m.status }
  return <StatusChip tone={x.tone} icon={x.icon}>{x.label}</StatusChip>
}

function GroupStatus({ tagId, g, accountsKnown, onRetried }: { tagId: string; g: TgTagGroupInfo; accountsKnown: boolean; onRetried: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const [busy, setBusy] = useState<string | null>(null)
  const c = { joined: 0, queued: 0, failed: 0 }
  for (const m of g.members) {
    if (m.status === 'failed') c.failed++
    else if (m.status === 'queued') c.queued++
    else c.joined++
  }
  const [open, setOpen] = useState(c.failed > 0 || c.queued > 0)
  async function retry(account?: string) {
    setBusy(account ?? '*')
    try {
      const r = await tgTags.retry(tagId, { chat_id: g.chat_id, account })
      toast('ok', t('{n} joins were queued again', { n: n(r.requeued) }))
      onRetried()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(null)
    }
  }
  if (g.members.length === 0) return <p className="muted small tg-gs-none">{accountsKnown ? t('No account will join yet. Give the tag to accounts first.') : ''}</p>
  return (
    <div className="tg-gs">
      <div className="tg-gs-sum">
        <button type="button" className="tg-link" aria-expanded={open} onClick={() => setOpen((o) => !o)}>
          {open ? t('Hide the accounts') : t('Show the accounts')}
        </button>
        <span className="tg-gs-counts">
          <span className="ok">{t('{n} joined', { n: n(c.joined) })}</span>
          {c.queued > 0 && <span className="warn">{t('{n} in queue', { n: n(c.queued) })}</span>}
          {c.failed > 0 && <span className="danger">{t('{n} failed', { n: n(c.failed) })}</span>}
        </span>
        {c.failed > 0 && <Button variant="secondary" size="sm" icon={RotateCw} loading={busy === '*'} onClick={() => void retry()}>{t('Try all again')}</Button>}
      </div>
      {open && (
        <ul className="tg-members">
          {g.members.map((m) => (
            <li key={m.account} className={'tg-member is-' + m.status}>
              <code className="ltr" dir="ltr">{m.account}</code>
              <JoinChip m={m} />
              <span className="tg-member-why">
                {reasonText(m.reason, t)}
                {m.status === 'queued' && m.next_attempt_at && <> <span className="muted">{t('Next try')} <DateText iso={m.next_attempt_at} style="relative" /></span></>}
              </span>
              {m.status === 'failed' && <Button variant="ghost" size="sm" icon={RotateCw} loading={busy === m.account} onClick={() => void retry(m.account)}>{t('Try again')}</Button>}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

function AccountsDialog({ tag, all, onClose, onDone }: { tag: TgTag; all: TgAccount[]; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const fail = useFail()
  const free = all.filter((a) => !tag.accounts.includes(a.name))
  const [pick, setPick] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const allOn = free.length > 0 && pick.length === free.length
  async function go() {
    setBusy(true)
    try {
      await tgTags.accounts(pick, [tag.id], [])
      onDone()
    } catch (e) {
      if (e instanceof ApiError && e.reason === 'too_many_tags') fail(new Error(t('An account can have at most 16 tags.')))
      else fail(e)
      setBusy(false)
    }
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('Add accounts to {name}', { name: tag.name })}
      icon={Users}
      actions={
        <>
          <button type="button" data-ui="btn" className="btn btn-secondary" onClick={onClose}>{t('Cancel')}</button>
          <Button variant="primary" loading={busy} disabled={pick.length === 0 || pick.length > 100} onClick={() => void go()}>{t('Add {n} accounts', { n: n(pick.length) })}</Button>
        </>
      }
    >
      {free.length === 0 ? (
        <p className="tg-empty">{t('Every account already has this tag.')}</p>
      ) : (
        <div className="stack-sm">
          <label className="tg-pick is-all">
            <input type="checkbox" checked={allOn} onChange={() => setPick(allOn ? [] : free.map((a) => a.name))} />
            <span className="tg-pick-name">{t('Select all')}</span>
          </label>
          <ul className="tg-checklist">
            {free.map((a) => (
              <li key={a.name}>
                <label className={'tg-pick' + (pick.includes(a.name) ? ' is-on' : '')}>
                  <input type="checkbox" checked={pick.includes(a.name)} onChange={() => setPick(pick.includes(a.name) ? pick.filter((x) => x !== a.name) : [...pick, a.name])} />
                  <code className="ltr tg-pick-name" dir="ltr">{a.name}</code>
                  {a.display && <span className="muted small">{a.display}</span>}
                </label>
              </li>
            ))}
          </ul>
          <p className="muted small">{t('The accounts get the permissions at once and join the groups one by one.')}</p>
        </div>
      )}
    </Dialog>
  )
}

export function AdminTgTagPage({ id }: { id: string }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const isNew = id === 'new'
  const [fast, setFast] = useState(false)
  const live = useLive(() => tgTags.list(), [], fast ? 5000 : 30_000)
  const accs = useLive(() => tgAccounts.list(), [], 60_000)
  const tag: TgTag | null = isNew ? null : (live.data?.tags.find((x) => x.id === id) ?? null)

  const [draft, setDraft] = useState<Draft>(EMPTY)
  const [base, setBase] = useState(JSON.stringify(EMPTY))
  const [baseVersion, setBaseVersion] = useState(0)
  const [ready, setReady] = useState(isNew)
  const [conflict, setConflict] = useState(false)
  const [saving, setSaving] = useState(false)
  const [nameErr, setNameErr] = useState<string | null>(null)
  const [groupErr, setGroupErr] = useState<string | null>(null)
  const [del, setDel] = useState(false)
  const [delBusy, setDelBusy] = useState(false)
  const [addAcc, setAddAcc] = useState(false)
  const [busyAcc, setBusyAcc] = useState<string | null>(null)
  const addRef = useRef<HTMLButtonElement>(null)

  const dirty = JSON.stringify(draft) !== base
  const stale = !!tag && ready && tag.version !== baseVersion
  const queued = !!tag && tag.groups.some((g) => g.members.some((m) => m.status === 'queued'))
  useEffect(() => setFast(queued), [queued])

  const load = (x: TgTag) => {
    const d = toDraft(x)
    setDraft(d)
    setBase(JSON.stringify(d))
    setBaseVersion(x.version)
    setConflict(false)
    setReady(true)
  }
  // first load, and silently following the server while nothing is typed
  useEffect(() => {
    if (!tag) return
    if (!ready || (!dirty && tag.version !== baseVersion)) load(tag)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tag?.version, tag?.id, ready])

  useEffect(() => {
    if (!dirty) return
    const on = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener('beforeunload', on)
    return () => window.removeEventListener('beforeunload', on)
  }, [dirty])

  const back = { to: '/admin/tg-tags', label: t('Tags') }
  if (!isNew && live.loading) return <><PageHeader title="…" back={back} /><Skeleton.Page /></>
  if (live.error === TG_OFF) return <><PageHeader title={t('Tags')} back={back} /><EmptyState icon={CircleHelp} title={t('This feature is switched off')} /></>
  if (live.error && !live.data) return <><PageHeader title={t('Tags')} back={back} /><ErrorState error={live.error} onRetry={live.reload} /></>
  if (!isNew && !tag)
    return (
      <>
        <PageHeader title={t('Tags')} back={back} />
        <EmptyState icon={CircleHelp} title={t('This tag does not exist')}>{t('It may have been deleted. Go back to the list.')}</EmptyState>
      </>
    )
  if (!ready) return <><PageHeader title="…" back={back} /><Skeleton.Page /></>

  const accounts = accs.data?.accounts ?? []
  const set = (p: Partial<Draft>) => setDraft({ ...draft, ...p })
  const setGroup = (i: number, p: Partial<DraftGroup>) => set({ groups: draft.groups.map((g, k) => (k === i ? { ...g, ...p } : g)) })

  function check(): boolean {
    const nm = draft.name.trim()
    let ok = true
    if (!nm) { setNameErr(t('Write a name for the tag.')); ok = false }
    else if ([...nm].length > 32) { setNameErr(t('The name can be up to 32 characters.')); ok = false }
    else setNameErr(null)
    const seen = new Set<string>()
    let ge: string | null = null
    for (const g of draft.groups) {
      const c = g.chat.trim()
      if (!CHAT_RE.test(c)) ge = t('A group number is negative, like -1001234567890.')
      else if (seen.has(c)) ge = t('The same group is listed twice.')
      else if (!g.inviter) ge = t('Choose the inviting account for every group.')
      else if ([...g.title].length > 128) ge = t('A group name can be up to 128 characters.')
      seen.add(c)
      if (ge) break
    }
    setGroupErr(ge)
    return ok && !ge
  }

  async function save() {
    if (!check()) return
    setSaving(true)
    try {
      const groups: TgTagGroup[] = draft.groups.map((g) => ({ chat_id: Number(g.chat.trim()), title: g.title.trim() || undefined, inviter: g.inviter }))
      const r = await tgTags.save({ id: isNew ? undefined : id, version: isNew ? 0 : baseVersion, name: draft.name.trim(), policy: draft.policy, groups })
      if (isNew) {
        toast('ok', t('The tag was created'))
        window.location.hash = '/admin/tg-tags/' + r.tag.id
        return
      }
      load(r.tag)
      live.reload()
      const cnt = r.tag.accounts.length
      toast('ok', cnt > 0 ? t('Saved. It applies to {n} accounts immediately.', { n: n(cnt) }) : t('Saved. No account has this tag yet.'))
    } catch (e) {
      if (e instanceof ApiError && e.reason === 'version_conflict') {
        setConflict(true)
        live.reload()
      } else if (e instanceof ApiError && e.reason === 'tag_name_taken') setNameErr(t('Another tag already has this name.'))
      else if (e instanceof ApiError && e.reason === 'inviter_not_found') setGroupErr(t('One of the inviting accounts does not exist.'))
      else if (e instanceof ApiError && e.reason === 'tags_unreadable') toast('error', t('The tag file on the server cannot be read, so nothing was saved. It has to be fixed on the server.'))
      else fail(e)
    } finally {
      setSaving(false)
    }
  }

  async function removeAccount(name: string) {
    setBusyAcc(name)
    try {
      await tgTags.accounts([name], [], [id])
      live.reload()
    } catch (e) {
      fail(e)
    } finally {
      setBusyAcc(null)
    }
  }

  async function doDelete() {
    if (!tag) return
    setDelBusy(true)
    try {
      await tgTags.remove(id, tag.version)
      toast('ok', t('The tag was deleted'))
      window.location.hash = '/admin/tg-tags'
    } catch (e) {
      setDel(false)
      if (e instanceof ApiError && e.reason === 'version_conflict') {
        toast('error', t('Someone changed this tag a moment ago. Check it and delete again.'))
        live.reload()
      } else fail(e)
    } finally {
      setDelBusy(false)
    }
  }

  const serverGroup = (chat: string): TgTagGroupInfo | undefined => (tag ? tag.groups.find((g) => String(g.chat_id) === chat.trim()) : undefined)
  const cnt = tag?.accounts.length ?? 0

  return (
    <>
      <PageHeader title={isNew ? t('New tag') : tag?.name ?? ''} back={back} />
      <div className="tg-page">
        {(conflict || (stale && dirty)) && (
          <Notice tone="warn" title={t('Someone else changed this tag')}>
            <p>{t('Your edits are still here and nothing was lost. Load their version and lose your edits, or keep yours and save over theirs.')}</p>
            <div className="tg-conflict-actions">
              <Button variant="secondary" onClick={() => tag && load(tag)}>{t('Load their version')}</Button>
              <Button variant="primary" onClick={() => { if (tag) { setBaseVersion(tag.version); setConflict(false) } }}>{t('Keep my edits')}</Button>
            </div>
          </Notice>
        )}

        <Card as="section">
          <CardHeader title={t('Name and permissions')} lead={isNew ? undefined : t('Every account with this tag has these permissions in addition to its own.')} />
          <div className="stack-sm">
            <Field label={t('Tag name')} required error={nameErr} hint={t('Up to 32 characters. You can rename it later.')}>
              <TextInput data-initial="" value={draft.name} maxLength={64} autoComplete="off" onChange={(e) => { set({ name: e.target.value }); setNameErr(null) }} />
            </Field>
            <PolicyFields draft={draft.policy} onChange={(p) => set({ policy: p })} mode="tag" disabled={saving} />
          </div>
        </Card>

        <Card as="section">
          <CardHeader title={t('Groups')} lead={t('Accounts with this tag join these groups by themselves, about one join a minute. The inviting account must be our own account that is an admin of the group and may invite. A group listed here is also allowed for writing.')} />
          <div className="stack-sm">
            {draft.groups.length === 0 && <p className="tg-empty">{t('No group. Add one if the accounts of this tag must be inside a group of ours.')}</p>}
            {draft.groups.map((g, i) => {
              const sg = serverGroup(g.chat)
              return (
                <div key={i} className="tg-group">
                  <div className="tg-group-edit">
                    <Field label={t('Group number')}>
                      <TextInput ltr inputMode="numeric" value={g.chat} placeholder="-1001234567890" autoComplete="off" onChange={(e) => { setGroup(i, { chat: e.target.value }); setGroupErr(null) }} />
                    </Field>
                    <Field label={t('Group name')} optional>
                      <TextInput value={g.title} maxLength={128} autoComplete="off" onChange={(e) => setGroup(i, { title: e.target.value })} />
                    </Field>
                    <Field label={t('Inviting account')}>
                      <Select value={g.inviter} onChange={(e) => { setGroup(i, { inviter: e.target.value }); setGroupErr(null) }}>
                        <option value="">{t('Choose an account')}</option>
                        {g.inviter && !accounts.some((a) => a.name === g.inviter) && <option value={g.inviter}>{g.inviter}</option>}
                        {accounts.map((a) => <option key={a.name} value={a.name}>{a.name}</option>)}
                      </Select>
                    </Field>
                    <IconButton icon={X} label={t('Remove this group')} onClick={() => set({ groups: draft.groups.filter((_, k) => k !== i) })} />
                  </div>
                  {sg && tag ? <GroupStatus tagId={tag.id} g={sg} accountsKnown onRetried={live.reload} /> : <p className="muted small">{isNew || !g.chat.trim() ? '' : t('Not saved yet. The accounts join after you save.')}</p>}
                </div>
              )
            })}
            {groupErr && <p className="field-error" role="alert">{groupErr}</p>}
            <div>
              <Button variant="secondary" icon={Plus} disabled={draft.groups.length >= MAX_GROUPS} onClick={() => set({ groups: [...draft.groups, { chat: '', title: '', inviter: '' }] })}>{t('Add a group')}</Button>
            </div>
          </div>
        </Card>

        {!isNew && tag && (
          <Card as="section">
            <CardHeader title={<>{t('Accounts with this tag')} <span className="muted num">{n(cnt)}</span></>} action={<Button ref={addRef} variant="secondary" icon={Plus} onClick={() => setAddAcc(true)}>{t('Add accounts')}</Button>} />
            <div className="stack-sm">
              {cnt === 0 ? (
                <p className="tg-empty">{t('No account has this tag yet.')}</p>
              ) : (
                <ul className="tg-chips">
                  {tag.accounts.map((a) => (
                    <li key={a} className="tg-chip">
                      <a href={'#/admin/tg-accounts/' + a}><bdi dir="ltr">{a}</bdi></a>
                      <IconButton icon={X} size="sm" label={t('Take the tag off {name}', { name: a })} disabled={busyAcc === a} onClick={() => void removeAccount(a)} />
                    </li>
                  ))}
                </ul>
              )}
              <p className="muted small">{t('Removing a tag takes its permissions away at once. The account does not leave the groups it already joined.')}</p>
            </div>
          </Card>
        )}

        {!isNew && tag && (
          <Card as="section" className="tg-danger">
            <CardHeader title={t('Delete the tag')} lead={t('The accounts stay; they only lose the permissions that came from this tag.')} />
            <div><Button variant="danger" icon={Trash2} onClick={() => setDel(true)}>{t('Delete the tag…')}</Button></div>
          </Card>
        )}
      </div>

      <div className={'tg-savebar' + (dirty || isNew ? ' is-on' : '')} role="region" aria-label={t('Save')}>
        {dirty ? <StatusChip tone="warn" icon={Clock}>{t('Unsaved changes')}</StatusChip> : <span className="muted small">{isNew ? '' : t('Everything is saved')}</span>}
        <span className="tg-savebar-btns">
          {dirty && !isNew && <Button variant="ghost" onClick={() => tag && load(tag)}>{t('Discard changes')}</Button>}
          <Button variant="primary" icon={Check} loading={saving} disabled={!dirty} onClick={() => void save()}>{isNew ? t('Create the tag') : t('Save the tag')}</Button>
        </span>
      </div>

      {addAcc && tag && (
        <AccountsDialog tag={tag} all={accounts} onClose={() => { setAddAcc(false); window.setTimeout(() => addRef.current?.focus(), 0) }} onDone={() => { setAddAcc(false); live.reload() }} />
      )}
      <Confirm
        open={del}
        title={t('Delete the tag {name}?', { name: tag?.name ?? '' })}
        consequence={cnt > 0 ? t('{n} accounts lose the permissions that came from this tag. They stay in the groups they joined.', { n: n(cnt) }) : t('No account has this tag, so no account is affected.')}
        confirmLabel={t('Delete the tag')}
        busy={delBusy}
        onClose={() => setDel(false)}
        onConfirm={() => void doDelete()}
      />
    </>
  )
}
