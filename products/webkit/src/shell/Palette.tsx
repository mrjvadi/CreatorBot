import { Fragment, useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { CornerDownLeft, Search, X, type LucideIcon } from 'lucide-react'
import { useT } from '../i18n'
import { navigate } from '../lib'
import { Highlight, norm } from './search'
import type { PaletteAction, PaletteRecord, ShellItem } from './types'

type Result = { key: string; group: string; label: string; sub?: string; icon: LucideIcon; go: () => void }

export function Palette({ open, onClose, items, actions, loadRecords, recent, remember }: { open: boolean; onClose: () => void; items: ShellItem[]; actions: PaletteAction[]; loadRecords?: () => Promise<PaletteRecord[]>; recent: string[]; remember: (p: string) => void }) {
  const { t } = useT()
  const ref = useRef<HTMLDialogElement>(null)
  const [q, setQ] = useState('')
  const [sel, setSel] = useState(0)
  const [records, setRecords] = useState<PaletteRecord[] | null>(null)
  const loaded = useRef(false)
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (open && !d.open) {
      setQ('')
      setSel(0)
      d.showModal()
      if (!loaded.current && loadRecords) {
        loaded.current = true
        loadRecords().then(setRecords, () => setRecords([]))
      }
    }
    if (!open && d.open) d.close()
  }, [open, loadRecords])

  const results = useMemo<Result[]>(() => {
    const nq = norm(q.trim())
    const match = (s: string) => !nq || norm(s).includes(nq)
    const out: Result[] = []
    const go = (p: string) => () => {
      remember(p)
      onClose()
      navigate(p)
    }
    if (!nq) {
      for (const p of recent) {
        const it = items.find((i) => i.path === p)
        if (it) out.push({ key: 'r' + p, group: t('Recent'), label: t(it.label), icon: it.icon, go: go(p) })
      }
    }
    for (const it of items) if (match(t(it.label))) out.push({ key: 'p' + it.path, group: t('Pages'), label: t(it.label), icon: it.icon, go: go(it.path) })
    for (const a of actions)
      if (match(a.label))
        out.push({
          key: 'a' + a.id,
          group: t('Actions'),
          label: a.label,
          icon: a.icon,
          go: () => {
            onClose()
            if (a.to) navigate(a.to)
            else a.run?.()
          },
        })
    if (nq && records) {
      let n = 0
      for (const r of records) {
        if (n >= 12) break
        if (match(r.label) || match(r.sub ?? '')) {
          n++
          out.push({ key: 'x' + r.id, group: r.group, label: r.label, sub: r.sub, icon: r.icon, go: go(r.to) })
        }
      }
    }
    return out
  }, [q, items, actions, records, recent, t, onClose, remember])

  useEffect(() => setSel(0), [q])
  useEffect(() => {
    ref.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' })
  }, [sel])

  function onKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setSel((s) => Math.min(results.length - 1, s + 1))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setSel((s) => Math.max(0, s - 1))
    } else if (e.key === 'Enter') {
      e.preventDefault()
      results[sel]?.go()
    }
  }
  let last = ''
  return (
    <dialog ref={ref} className="palette" onClose={onClose} onClick={(e) => e.target === ref.current && onClose()} aria-label={t('Search')}>
      <div className="pal-input">
        <Search aria-hidden />
        <input value={q} onChange={(e) => setQ(e.target.value)} onKeyDown={onKey} placeholder={t('Search pages, actions and records…')} aria-label={t('Search')} role="combobox" aria-expanded aria-controls="pal-list" autoComplete="off" />
        <button type="button" className="ghost icon" onClick={onClose} aria-label={t('Close')}>
          <X />
        </button>
      </div>
      <div className="pal-list" id="pal-list" role="listbox">
        {results.length === 0 && <div className="pal-empty">{q.trim() && !records && loadRecords ? t('Loading…') : t('Nothing found. Try a page name, a code or a title.')}</div>}
        {results.map((r, i) => {
          const head = r.group !== last
          last = r.group
          return (
            <Fragment key={r.key}>
              {head && <div className="pal-group">{r.group}</div>}
              <div role="option" aria-selected={i === sel} className="pal-item" onMouseMove={() => sel !== i && setSel(i)} onClick={r.go}>
                <r.icon aria-hidden />
                <span>
                  <Highlight text={r.label} q={q.trim()} />
                </span>
                {r.sub && <span className="sub">{r.sub}</span>}
              </div>
            </Fragment>
          )
        })}
      </div>
      <div className="pal-foot">
        <span>
          <kbd>↑</kbd>
          <kbd>↓</kbd> {t('Navigate')}
        </span>
        <span>
          <kbd>
            <CornerDownLeft size={11} aria-hidden />
          </kbd>{' '}
          {t('Go to page')}
        </span>
        <span>
          <kbd>Esc</kbd> {t('Close')}
        </span>
      </div>
    </dialog>
  )
}
