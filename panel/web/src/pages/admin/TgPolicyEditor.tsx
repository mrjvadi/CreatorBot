import { useState } from 'react'
import { AlertTriangle, Plus, Tag, X } from 'lucide-react'
import { type TgPolicy, type TgPolicyReply } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { Button, Confirm, Field, IconButton, Notice, TextInput } from '../../ui'
import '../../styles/pages/tg-accounts.css'

// The policy editor shared by the account page and the tag page. It edits
// one Policy object it does not own (the caller keeps the draft and saves).

const RISKY = ['*', 'bots']
export const isRisky = (v: string) => RISKY.includes(v.toLowerCase())
export const SERVICE_OPTIONS = [
  { id: 'platform-backup', label: 'Platform backup service' },
  { id: 'media-archive', label: 'Media archive service' },
  { id: 'creator', label: 'Creator service' },
  { id: 'wallet', label: 'Wallet service' },
  { id: 'ads', label: 'Advertising service' },
  { id: 'tgagent-mcp', label: 'Telegram agent client' },
] as const

type ListKind = 'write' | 'callers'

function ListEditor({ kind, label, hint, items, onAdd, onRemove, quick, placeholder, empty, disabled }: { kind: ListKind; label: string; hint: string; items: string[]; onAdd: (v: string) => void; onRemove: (v: string) => void; quick?: string[]; placeholder: string; empty: string; disabled?: boolean }) {
  const { t } = useT()
  const [v, setV] = useState('')
  const [err, setErr] = useState<string | null>(null)
  function add(x: string) {
    const val = x.trim()
    if (!val) return setErr(t('Write a value first.'))
    if (/\s/.test(val) || val.length > 128) return setErr(t('No spaces, up to 128 characters.'))
    if (items.some((i) => i.toLowerCase() === val.toLowerCase())) return setErr(t('It is already in the list.'))
    setErr(null)
    setV('')
    onAdd(val)
  }
  return (
    <fieldset className="tg-list">
      <legend className="tg-legend">{label}</legend>
      <p className="muted small">{hint}</p>
      {items.length === 0 ? (
        <p className="tg-empty">{empty}</p>
      ) : (
        <ul className="tg-chips">
          {items.map((i) => (
            <li key={i} className={'tg-chip' + (kind === 'write' && isRisky(i) ? ' is-risky' : '')}>
              {kind === 'write' && isRisky(i) && <AlertTriangle aria-hidden />}
              <bdi dir="ltr">{i}</bdi>
              <IconButton icon={X} size="sm" label={t('Remove {v}', { v: i })} onClick={() => onRemove(i)} />
            </li>
          ))}
        </ul>
      )}
      <div className="tg-add-row">
        <Field label={t('Add a value')} error={err}>
          <TextInput ltr value={v} placeholder={placeholder} autoComplete="off" autoCapitalize="off" spellCheck={false} onChange={(e) => setV(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); add(v) } }} />
        </Field>
        <Button variant="secondary" icon={Plus} onClick={() => add(v)}>{t('Add')}</Button>
      </div>
      {quick && quick.filter((q) => !items.includes(q)).length > 0 && (
        <div className="tg-quick" role="group" aria-label={t('Quick add')}>
          {quick.filter((q) => !items.includes(q)).map((q) => (
            <button key={q} type="button" className="fchip" disabled={disabled} onClick={() => add(q)}><Plus aria-hidden /><bdi dir="ltr">{q}</bdi></button>
          ))}
        </div>
      )}
    </fieldset>
  )
}

const num = (s: string, max: number) => Math.min(max, Math.max(0, Math.floor(Number(s) || 0)))

// PolicyFields: «mode» only changes the wording (a tag's 0 means «not set by
// this tag», an account's 0 means the service default).
export function PolicyFields({ draft, onChange, mode, disabled }: { draft: TgPolicy; onChange: (p: TgPolicy) => void; mode: 'account' | 'tag'; disabled?: boolean }) {
  const { t } = useT()
  const [risky, setRisky] = useState<string | null>(null)
  const set = (p: Partial<TgPolicy>) => onChange({ ...draft, ...p })
  const addWrite = (v: string) => (isRisky(v) ? setRisky(v) : set({ write_allow: [...draft.write_allow, v] }))
  const present = draft.write_allow.filter(isRisky)
  const serviceOptions = SERVICE_OPTIONS.filter((service) => !draft.callers.includes(service.id))
  const isTag = mode === 'tag'
  return (
    <>
      <ListEditor
        kind="write"
        label={t('May write to')}
        hint={isTag ? t('Values: @username, a numeric id, +invitehash, me (Saved Messages), bots. A numeric id only permits writing; our own groups belong in the groups section, so the accounts join them by themselves.') : t('Values: @username, a numeric id, +invitehash, me (Saved Messages), bots.')}
        items={draft.write_allow}
        onAdd={addWrite}
        onRemove={(v) => set({ write_allow: draft.write_allow.filter((x) => x !== v) })}
        quick={['me', 'bots']}
        placeholder="@username"
        empty={isTag ? t('This tag adds no destination.') : t('Nowhere. The account can only read.')}
        disabled={disabled}
      />
      {present.map((v) => (
        <Notice key={v} tone="warn" title={<>{t('Risk of')} <bdi dir="ltr">{v}</bdi></>}>
          {v === '*'
            ? t('With *, anyone on Telegram can be a recipient. Reading chats is not restricted, so a tricked agent could send private chats to anyone. Use it only for a short test.')
            : t('With bots, any bot can be a recipient. Reading chats is not restricted, so a tricked agent could send private chats to any bot.')}
        </Notice>
      ))}
      <ListEditor
        kind="callers"
        label={t('Services allowed to use it (callers)')}
        hint={t('Choose a service or enter its ID. It also needs its own service credentials.')}
        items={draft.callers}
        onAdd={(v) => set({ callers: [...draft.callers, v] })}
        onRemove={(v) => set({ callers: draft.callers.filter((x) => x !== v) })}
        placeholder="service-id"
        empty={isTag ? t('This tag allows no service.') : t('No service may use this account.')}
      />
      {serviceOptions.length > 0 && (
        <div className="tg-quick" role="group" aria-label={t('Main services')}>
          {serviceOptions.map((service) => (
            <button key={service.id} type="button" className="fchip" disabled={disabled} onClick={() => set({ callers: [...draft.callers, service.id] })}>
              <Plus aria-hidden /> {t(service.label)} <bdi dir="ltr">{service.id}</bdi>
            </button>
          ))}
        </div>
      )}
      {draft.callers.length > 0 && <p className="muted small">{t('Allowed services can read chats this account can access and send to the destinations above.')}</p>}
      <div className="tg-nums">
        <Field label={t('New recipients per day (at most)')} hint={isTag ? t('0 to 1000. 0 means this tag does not set it. When several tags set it, the strictest one applies.') : t('0 to 1000. 0 uses the service default (10).')}>
          <TextInput ltr type="number" min={0} max={1000} inputMode="numeric" value={String(draft.max_new_recipients_per_day)} onChange={(e) => set({ max_new_recipients_per_day: num(e.target.value, 1000) })} />
        </Field>
        <Field label={t('Longest flood-wait to sit through (seconds)')} hint={isTag ? t('0 to 600. 0 means this tag does not set it. When several tags set it, the strictest one applies.') : t('0 to 600. 0 means 60. A longer wait asked by Telegram is refused instead.')}>
          <TextInput ltr type="number" min={0} max={600} inputMode="numeric" value={String(draft.flood_wait_cap_seconds)} onChange={(e) => set({ flood_wait_cap_seconds: num(e.target.value, 600) })} />
        </Field>
      </div>
      <Confirm
        open={risky !== null}
        title={t('Allow writing to {v}?', { v: risky ?? '' })}
        consequence={risky === '*' ? t('Anyone on Telegram could receive messages from this account, and a tricked agent could leak private chats to them.') : t('Any bot could receive messages from this account, and a tricked agent could leak private chats to a bot.')}
        confirmLabel={t('Allow it')}
        onClose={() => setRisky(null)}
        onConfirm={() => {
          if (risky) set({ write_allow: [...draft.write_allow, risky] })
          setRisky(null)
        }}
      />
    </>
  )
}

// Inherited: what the account gets from its tags, read-only, each entry
// labelled with the tag it comes from. Hidden when nothing is inherited.
export function Inherited({ reply }: { reply: TgPolicyReply }) {
  const { t } = useT()
  const names: Record<string, string> = {}
  for (const x of reply.tags ?? []) names[x.id] = x.name
  const from = (ids: string[] | undefined) => (ids ?? []).filter((i) => i !== 'own')
  const row = (m: Record<string, string[]> | undefined, items: string[] | undefined) =>
    (items ?? []).map((v) => ({ v, tags: from(m?.[v]) })).filter((x) => x.tags.length > 0)
  const writes = row(reply.sources?.write_allow, reply.effective?.write_allow)
  const callers = row(reply.sources?.callers, reply.effective?.callers)
  const lim = (ids: string[] | undefined, v: number | undefined) => (v && from(ids).length > 0 && !(ids ?? []).includes('own') ? { v, tags: from(ids) } : null)
  const perDay = lim(reply.sources?.max_new_recipients_per_day, reply.effective?.max_new_recipients_per_day)
  const flood = lim(reply.sources?.flood_wait_cap_seconds, reply.effective?.flood_wait_cap_seconds)
  if (!writes.length && !callers.length && !perDay && !flood) return null
  const tagNames = (ids: string[]) => ids.map((i) => names[i] ?? i).join('، ')
  const chips = (rows: { v: string; tags: string[] }[]) => (
    <ul className="tg-chips">
      {rows.map((r) => (
        <li key={r.v} className="tg-chip is-inherited">
          <bdi dir="ltr">{r.v}</bdi>
          <span className="tg-from"><Tag aria-hidden />{tagNames(r.tags)}</span>
        </li>
      ))}
    </ul>
  )
  return (
    <div className="tg-inherited" role="group" aria-label={t('Inherited from tags')}>
      <h3>{t('Inherited from tags')}</h3>
      <p className="muted small">{t('These come from the tags and cannot be edited here. Change them on the tag page.')}</p>
      {writes.length > 0 && <div><span className="tg-sub">{t('May write to')}</span>{chips(writes)}</div>}
      {callers.length > 0 && <div><span className="tg-sub">{t('Services allowed to use it (callers)')}</span>{chips(callers)}</div>}
      {perDay && <p className="tg-lim">{t('New recipients per day (at most)')}: <b className="num">{n(perDay.v)}</b> <span className="tg-from"><Tag aria-hidden />{tagNames(perDay.tags)}</span></p>}
      {flood && <p className="tg-lim">{t('Longest flood-wait to sit through (seconds)')}: <b className="num">{n(flood.v)}</b> <span className="tg-from"><Tag aria-hidden />{tagNames(flood.tags)}</span></p>}
    </div>
  )
}
