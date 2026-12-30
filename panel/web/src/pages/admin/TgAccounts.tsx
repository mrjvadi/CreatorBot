import { useEffect, useRef, useState } from 'react'
import { Clock, Hourglass, Plug, Plus, Smartphone, Tag, UserX, Wifi, WifiOff, X } from 'lucide-react'
import { tgAccounts, tgTags, type TgAccount, type TgTag } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { Button, DateText, EmptyState, ErrorState, PageHeader, Select, Skeleton, StatusChip, useToast } from '../../ui'
import { useFail, useHashQuery, useLive } from './shared'
import { BulkTagDialog, TagChips, TgTabs } from './TgTagBits'
import { AddAccountDialog } from './TgAddDialog'
import '../../styles/pages/admin.css'
import '../../styles/pages/tg-accounts.css'

// Owner-only list of Telegram user accounts
// (design-system/.../pages/operator-tg-accounts.md §2.2).

export const TG_OFF = 'telegram accounts are not available'

// useNow ticks once a second while `active`, so a flood-wait countdown moves.
export function useNow(active: boolean): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!active) return
    setNow(Date.now())
    const id = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(id)
  }, [active])
  return now
}

export function leftText(sec: number, t: (k: string, p?: Record<string, string | number>) => string): string {
  if (sec >= 3600) return t('{h} h {m} min', { h: n(Math.floor(sec / 3600)), m: n(Math.floor((sec % 3600) / 60)) })
  if (sec >= 60) return t('{m} min {s} sec', { m: n(Math.floor(sec / 60)), s: n(sec % 60) })
  return t('{s} sec', { s: n(sec) })
}

// floodLeft: seconds of FLOOD_WAIT still to run, 0 when none.
export function floodLeft(a: TgAccount, now: number): number {
  if (!a.flood_until) return 0
  const end = new Date(a.flood_until).getTime()
  return isNaN(end) ? 0 : Math.max(0, Math.ceil((end - now) / 1000))
}

// The status is a word with an icon, never a colour alone. «Disconnected» is
// normal for a logged-in account: connections are made when needed.
export function TgStatus({ a }: { a: TgAccount }) {
  const { t } = useT()
  if (a.login_in_progress) return <StatusChip tone="info" icon={Hourglass}>{t('Logging in')}</StatusChip>
  if (!a.logged_in) return <StatusChip tone="warn" icon={UserX}>{t('Not logged in')}</StatusChip>
  if (a.connected) return <StatusChip tone="ok" icon={Wifi}>{t('Connected')}</StatusChip>
  return <StatusChip tone="neutral" icon={WifiOff}>{t('Disconnected')}</StatusChip>
}

export function FullAccessNote() {
  const { t } = useT()
  return <p className="tg-note muted small">{t('These accounts give full access to Telegram as that person. For automation, a separate account is advisable, not your main one.')}</p>
}

export function AdminTgAccountsPage() {
  const { t, tn } = useT()
  const toast = useToast()
  const fail = useFail()
  const list = useLive(() => tgAccounts.list(), [], 30_000)
  const tagList = useLive(() => tgTags.list(), [], 30_000)
  const [q, setQ] = useHashQuery()
  const [adding, setAdding] = useState(false)
  const [sel, setSel] = useState<string[]>([])
  const [bulk, setBulk] = useState<'add' | 'remove' | null>(null)
  const opener = useRef<HTMLButtonElement>(null)
  const accounts = list.data?.accounts ?? []
  const tags: TgTag[] = tagList.data?.tags ?? []
  const now = useNow(accounts.some((a) => !!a.flood_until))
  const tagF = q.get('tag') ?? ''
  const shown = accounts.filter((a) => (tagF === '' ? true : tagF === 'none' ? !(a.tags?.length) : !!a.tags?.some((x) => x.id === tagF)))
  const selShown = shown.filter((a) => sel.includes(a.name)).map((a) => a.name)
  const allOn = shown.length > 0 && selShown.length === shown.length
  const someOn = selShown.length > 0 && !allOn

  const add = (
    <Button ref={opener} variant="primary" icon={Plus} onClick={() => setAdding(true)}>
      {t('Add account')}
    </Button>
  )
  const head = (
    <>
      <PageHeader title={t('Telegram accounts')} lead={t('Telegram user accounts the platform and its agents work through.')} action={list.data && accounts.length > 0 ? add : undefined} />
      <TgTabs current="accounts" />
    </>
  )

  if (list.loading)
    return (
      <>
        {head}
        <Skeleton.List rows={3} />
      </>
    )
  if (list.error === TG_OFF)
    return (
      <>
        {head}
        <EmptyState icon={Smartphone} title={t('This feature is switched off')}>
          {t('Set TG_ACCOUNTS_OWNERS on the panel and start the tgagentd service to turn it on.')}
        </EmptyState>
      </>
    )
  if (list.error || !list.data)
    return (
      <>
        {head}
        <ErrorState error={list.error} onRetry={list.reload} />
      </>
    )

  const toggle = (name: string) => setSel((s) => (s.includes(name) ? s.filter((x) => x !== name) : [...s, name]))
  const toggleAll = () => setSel(allOn ? sel.filter((x) => !shown.some((a) => a.name === x)) : Array.from(new Set([...sel, ...shown.map((a) => a.name)])))
  const accountTags: Record<string, string[]> = {}
  for (const a of accounts) accountTags[a.name] = (a.tags ?? []).map((x) => x.id)
  const tooMany = selShown.length > 100

  async function apply(ids: string[]) {
    try {
      await tgTags.accounts(selShown, bulk === 'add' ? ids : [], bulk === 'remove' ? ids : [])
      toast('ok', bulk === 'add' ? t('The tag was added to {n} accounts', { n: n(selShown.length) }) : t('The tag was removed from {n} accounts', { n: n(selShown.length) }))
      setBulk(null)
      setSel([])
      list.reload()
      tagList.reload()
    } catch (e) {
      fail(e)
    }
  }

  return (
    <>
      {head}
      <FullAccessNote />
      {accounts.length === 0 && (
        <EmptyState icon={Smartphone} title={t('No account yet')} action={add}>
          {t('A Telegram account (not a bot) that the platform can use for you: read channels, send messages, test the bots you build. Each account has its own policy, and no service may use it until you allow it.')}
        </EmptyState>
      )}
      {accounts.length > 0 && (
        <div className="tga-strip" role="group" aria-label={t('Account summary')}>
          <span className="tga-stat"><b className="num">{n(accounts.length)}</b>{t('Accounts')}</span>
          <span className="tga-stat is-ok"><b className="num">{n(accounts.filter((a) => a.connected).length)}</b>{t('Connected')}</span>
          <span className="tga-stat is-warn"><b className="num">{n(accounts.filter((a) => !a.logged_in && !a.login_in_progress).length)}</b>{t('Not logged in')}</span>
          <span className="tga-stat is-warn"><b className="num">{n(accounts.filter((a) => !!a.flood_until && floodLeft(a, now) > 0).length)}</b>{t('Limited by Telegram')}</span>
        </div>
      )}
      {accounts.length > 0 && (
        <div className={'tg-listcard' + (list.refreshing ? ' is-refreshing' : '')}>
          <div className="tg-bar">
            <label className="tg-check" title={t('Select all')}>
              <input
                type="checkbox"
                checked={allOn}
                ref={(el) => { if (el) el.indeterminate = someOn }}
                disabled={shown.length === 0}
                onChange={toggleAll}
                aria-label={tagF ? t('Select all accounts in this list') : t('Select all')}
              />
            </label>
            {selShown.length === 0 ? (
              <>
                <span className="tg-count">{t('{n} accounts', { n: n(shown.length) })}</span>
                <div className="tg-filter">
                  <Select aria-label={t('Filter by tag')} value={tagF} onChange={(e) => { setQ({ tag: e.target.value || null }, true); setSel([]) }}>
                    <option value="">{t('All accounts')}</option>
                    <option value="none">{t('Accounts without a tag')}</option>
                    {tags.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
                  </Select>
                </div>
              </>
            ) : (
              <>
                <span className="tg-count" aria-live="polite">{t('{n} selected', { n: n(selShown.length) })}</span>
                <div className="tg-bulk">
                  <Button variant="primary" icon={Tag} disabled={tooMany} onClick={() => setBulk('add')}>{t('Add tag')}</Button>
                  <Button variant="secondary" disabled={tooMany} onClick={() => setBulk('remove')}>{t('Remove tag')}</Button>
                  <Button variant="ghost" icon={X} onClick={() => setSel([])}>{t('Clear selection')}</Button>
                </div>
              </>
            )}
          </div>
          {tooMany && <p className="field-error tg-bar-err">{t('At most 100 accounts at a time.')}</p>}
          {shown.length === 0 ? (
            <p className="tg-empty tg-empty-pad">{t('No account has this tag.')}</p>
          ) : (
            <ul className="tga-grid" aria-label={t('Telegram accounts')}>
              {shown.map((a) => {
                const left = floodLeft(a, now)
                const on = sel.includes(a.name)
                return (
                  <li key={a.name} className={'tga-card' + (on ? ' is-on' : '')}>
                    <div className="tga-top">
                      <label className="tg-check">
                        <input type="checkbox" checked={on} onChange={() => toggle(a.name)} aria-label={t('Select {name}', { name: a.name })} />
                      </label>
                      <span className="tga-avatar" aria-hidden><Smartphone /></span>
                      <a className="tga-name" href={'#/admin/tg-accounts/' + a.name}>
                        <strong>{a.display || a.name}</strong>
                        <span className="tga-sub">
                          <code className="ltr" dir="ltr">{a.name}</code>
                          {a.username && <bdi dir="ltr">@{a.username}</bdi>}
                        </span>
                      </a>
                      <TgStatus a={a} />
                    </div>
                    {left > 0 && <p className="tg-flood tga-flood">{t('Telegram limit: {left} left', { left: leftText(left, t) })}</p>}
                    <div className="tga-meta">
                      <span className="tga-used"><Clock aria-hidden />{a.last_used ? <DateText iso={a.last_used} style="relative" /> : t('Never used')}</span>
                      <span className={'tga-caller' + (a.callers.length ? '' : ' is-none')}>
                        <Plug aria-hidden />
                        {a.callers.length ? tn('{n} service may use it', '{n} services may use it', a.callers.length, { n: n(a.callers.length) }) : t('No service may use it')}
                      </span>
                    </div>
                    <TagChips tags={a.tags} />
                  </li>
                )
              })}
            </ul>
          )}
        </div>
      )}
      {accounts.length > 0 && <p className="muted small tg-foot">{t('A logged-in account shows «Disconnected» while idle; the connection is made when something needs it.')}</p>}
      {bulk && <BulkTagDialog mode={bulk} tags={tags} selected={selShown} accountTags={accountTags} onClose={() => setBulk(null)} onConfirm={apply} />}
      {adding && (
        <AddAccountDialog
          tags={tags}
          onClose={() => {
            setAdding(false)
            window.setTimeout(() => opener.current?.focus(), 0)
          }}
          onDone={(name, open) => {
            setAdding(false)
            list.reload()
            toast('ok', t('Account {name} added', { name }))
            if (open) window.location.hash = '/admin/tg-accounts/' + name
          }}
        />
      )}
    </>
  )
}
