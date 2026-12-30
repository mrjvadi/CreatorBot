import { can } from '../access'
import { Fragment, useEffect, useId, useMemo, useRef, useState, type ReactNode } from 'react'
import { Bot as BotIcon, CornerDownLeft, History, Moon, Plus, Search, Sun, Users, Wallet as WalletIcon, type LucideIcon } from 'lucide-react'
import type { Me } from '../api'
import { useBots } from '../data'
import { useT } from '../i18n'
import { navigate, useRoute } from '../lib'
import { useTheme } from '../ui'

// Ctrl/Cmd+K, «/» or a tap on the search field. Pages come from the one nav
// model, actions and the customer's own bots from the shared cache; for an
// operator a typed query can also be sent to the users / bots list (?q=).

export type PalettePage = { to: string; label: string; icon: LucideIcon; group: string }

type Row = { id: string; group: string; icon: LucideIcon; label: string; sub?: string; run: () => void }

const RECENT = 'panel.recent'
// Persian / Arabic letter variants, ZWNJ and digits compare equal
const norm = (s: string) =>
  s.toLowerCase().replace(/ي/g, 'ی').replace(/ك/g, 'ک').replace(/[‌‏‎]/g, '').replace(/[۰-۹]/g, (d) => String(d.charCodeAt(0) - 0x06f0)).replace(/[٠-٩]/g, (d) => String(d.charCodeAt(0) - 0x0660)).trim()

function readRecent(): string[] {
  try {
    const v = JSON.parse(localStorage.getItem(RECENT) || '[]')
    return Array.isArray(v) ? v.filter((x) => typeof x === 'string').slice(0, 5) : []
  } catch {
    return []
  }
}

/** remember a visited page (called by the shell on every route change) */
export function rememberPage(route: string, known: string[]) {
  if (route === '/' || !known.includes(route)) return
  try {
    const next = [route, ...readRecent().filter((r) => r !== route)].slice(0, 5)
    localStorage.setItem(RECENT, JSON.stringify(next))
  } catch {
    /* private mode */
  }
}

function Highlight({ text, q }: { text: string; q: string }): ReactNode {
  if (!q) return text
  const i = norm(text).indexOf(q)
  // positions only line up when normalisation kept the length
  if (i < 0 || norm(text).length !== text.toLowerCase().length) return text
  return (
    <>
      {text.slice(0, i)}
      <mark>{text.slice(i, i + q.length)}</mark>
      {text.slice(i + q.length)}
    </>
  )
}

export function CommandPalette({ open, onClose, me, pages }: { open: boolean; onClose: () => void; me?: Me; pages: PalettePage[] }) {
  const { t } = useT()
  const { resolved, toggle } = useTheme()
  const route = useRoute()
  const dlg = useRef<HTMLDialogElement>(null)
  const input = useRef<HTMLInputElement>(null)
  const listId = useId()
  const [q, setQ] = useState('')
  const [sel, setSel] = useState(0)
  const [bots] = useBots({ enabled: open && !!me })
  const [recent, setRecent] = useState<string[]>([])

  useEffect(() => {
    const d = dlg.current
    if (!d) return
    if (open && !d.open) {
      setQ('')
      setSel(0)
      setRecent(readRecent())
      d.showModal()
      window.requestAnimationFrame(() => input.current?.focus())
    }
    if (!open && d.open) d.close()
  }, [open])
  useEffect(() => {
    if (open) onClose()
    // a route change closes the palette
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [route])

  const go = (to: string) => {
    onClose()
    navigate(to)
  }
  const query = norm(q)

  const rows = useMemo(() => {
    const out: Row[] = []
    const gPages = t('Pages'), gActions = t('Actions'), gBots = t('My bots'), gRecent = t('Recent pages'), gAdmin = t('Search in the platform')
    const actions: Row[] = [
      { id: 'act-new', group: gActions, icon: Plus, label: t('New bot'), run: () => go('/new') },
      { id: 'act-topup', group: gActions, icon: WalletIcon, label: t('Top up the wallet'), run: () => go('/wallet') },
      { id: 'act-theme', group: gActions, icon: resolved === 'dark' ? Sun : Moon, label: resolved === 'dark' ? t('Switch to the light theme') : t('Switch to the dark theme'), run: () => { toggle(); onClose() } },
    ]
    const pageRows: Row[] = pages.map((p) => ({ id: 'p-' + p.to, group: gPages, icon: p.icon, label: p.label, sub: p.group, run: () => go(p.to) }))
    const botRows: Row[] = bots.state === 'ok' ? bots.data.items.map((b) => ({ id: 'b-' + b.id, group: gBots, icon: BotIcon, label: b.title || '@' + b.username, sub: b.username ? '@' + b.username : undefined, run: () => go('/bots/' + encodeURIComponent(b.id)) })) : []
    if (!query) {
      const rec = recent.map((r) => pages.find((p) => p.to === r)).filter((p): p is PalettePage => !!p)
      rec.forEach((p) => out.push({ id: 'r-' + p.to, group: gRecent, icon: History, label: p.label, sub: p.group, run: () => go(p.to) }))
      out.push(...actions, ...pageRows.slice(0, 8), ...botRows.slice(0, 4))
      return out
    }
    const hit = (r: Row) => norm(r.label + ' ' + (r.sub ?? '')).includes(query)
    out.push(...actions.filter(hit), ...pageRows.filter(hit), ...botRows.filter(hit).slice(0, 8))
    if (me?.admin) {
      if (can(me, 'users')) out.push({ id: 'adm-users', group: gAdmin, icon: Users, label: t('Find user «{q}»', { q: q.trim() }), sub: t('Users'), run: () => go('/admin/users?q=' + encodeURIComponent(q.trim())) })
      if (can(me, 'bots')) out.push({ id: 'adm-bots', group: gAdmin, icon: BotIcon, label: t('Find bot «{q}» among all customers', { q: q.trim() }), sub: t('Users’ bots'), run: () => go('/admin/instances?q=' + encodeURIComponent(q.trim())) })
    }
    return out
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query, pages, bots, recent, me?.admin, resolved, t])

  useEffect(() => setSel(0), [query])
  useEffect(() => {
    document.getElementById(listId + '-' + sel)?.scrollIntoView({ block: 'nearest' })
  }, [sel, listId])

  const onKey = (e: React.KeyboardEvent) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setSel((s) => (rows.length ? (s + 1) % rows.length : 0))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setSel((s) => (rows.length ? (s - 1 + rows.length) % rows.length : 0))
    } else if (e.key === 'Enter') {
      e.preventDefault()
      rows[sel]?.run()
    }
  }

  let lastGroup = ''
  return (
    <dialog ref={dlg} className="cb-palette" aria-label={t('Search and commands')} onClose={onClose} onClick={(e) => { if (e.target === e.currentTarget) onClose() }}>
      <div className="cb-pal-input">
        <Search aria-hidden />
        <input
          ref={input}
          type="text"
          role="combobox"
          aria-expanded="true"
          aria-controls={listId}
          aria-activedescendant={rows[sel] ? listId + '-' + sel : undefined}
          aria-label={t('Search pages, bots and actions')}
          placeholder={t('Search pages, bots and actions')}
          autoComplete="off"
          spellCheck={false}
          value={q}
          onChange={(e) => setQ(e.target.value)}
          onKeyDown={onKey}
        />
        <span className="kbd" aria-hidden>Esc</span>
      </div>
      <div className="cb-pal-list" role="listbox" id={listId} aria-label={t('Results')}>
        {rows.length === 0 && (
          <div className="cb-pal-empty" role="status">
            <strong>{t('Nothing matches «{q}»', { q: q.trim() })}</strong>
            <span>{t('Try a page name, a bot name or «wallet».')}</span>
          </div>
        )}
        {rows.map((r, i) => {
          const head = r.group !== lastGroup
          lastGroup = r.group
          return (
            <Fragment key={r.id}>
              {head && <div className="cb-pal-group" role="presentation">{r.group}</div>}
              <button type="button" id={listId + '-' + i} role="option" aria-selected={i === sel} tabIndex={-1} className="cb-pal-item" onMouseMove={() => setSel(i)} onClick={r.run}>
                <span className="ico"><r.icon aria-hidden /></span>
                <span className="txt"><Highlight text={r.label} q={query} /></span>
                {r.sub && <span className="sub">{r.sub}</span>}
              </button>
            </Fragment>
          )
        })}
      </div>
      <div className="cb-pal-foot" aria-hidden>
        <span><span className="kbd">↑↓</span> {t('Move')}</span>
        <span><span className="kbd"><CornerDownLeft size={11} /></span> {t('Open')}</span>
        <span><span className="kbd">Esc</span> {t('Close')}</span>
      </div>
    </dialog>
  )
}
