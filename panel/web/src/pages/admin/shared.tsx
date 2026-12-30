import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { MoreHorizontal } from 'lucide-react'
import { ApiError } from '../../api'
import { useT } from '../../i18n'
import { describe, n, useMedia } from '../../lib'
import { CopyButton, IconButton, useErrorText, useToast } from '../../ui'

// Pieces the operator pages share (lane B).

// ── URL state ──────────────────────────────────────────────────────────────
// Filters live in the hash query ("#/admin/instances?q=shop&status=healthy"),
// so back/forward and deep links work.

function readQuery(): URLSearchParams {
  const h = window.location.hash.replace(/^#/, '')
  const i = h.indexOf('?')
  return new URLSearchParams(i >= 0 ? h.slice(i + 1) : '')
}

export function useHashQuery(): [URLSearchParams, (patch: Record<string, string | null>, replace?: boolean) => void] {
  const [q, setQ] = useState(readQuery)
  useEffect(() => {
    const on = () => setQ(readQuery())
    window.addEventListener('hashchange', on)
    return () => window.removeEventListener('hashchange', on)
  }, [])
  const set = useCallback((patch: Record<string, string | null>, replace = false) => {
    const h = window.location.hash.replace(/^#/, '')
    const path = h.split('?')[0] || '/'
    const next = readQuery()
    for (const [k, v] of Object.entries(patch)) {
      if (v === null || v === '') next.delete(k)
      else next.set(k, v)
    }
    const s = next.toString()
    const hash = '#' + path + (s ? '?' + s : '')
    if (replace) {
      window.history.replaceState(null, '', hash)
      window.dispatchEvent(new HashChangeEvent('hashchange'))
    } else window.location.hash = hash
  }, [])
  return [q, set]
}

// usePageSize: 20 rows per page on a phone (<960px), 50 on a desktop. The URL
// keeps only the page number; if the size changes and the page no longer
// exists, the list steps back to the last page that does.
export function usePageSize(): number {
  return useMedia('(max-width: 959px)') ? 20 : 50
}

export function lastPage(total: number, size: number): number {
  return Math.max(1, Math.ceil(total / size))
}

// ── loading that keeps what it has ─────────────────────────────────────────

export type Live<T> = { data: T | null; error: string | null; loading: boolean; refreshing: boolean; updatedAt: number; reload: () => void }

// useLive loads on mount and when deps change, keeps the previous answer
// while a new one is on its way (no flash between pages of a list), and can
// refresh itself every `every` ms.
export function useLive<T>(load: () => Promise<T>, deps: unknown[], every = 0): Live<T> {
  const [st, setSt] = useState<{ data: T | null; error: string | null; at: number }>({ data: null, error: null, at: 0 })
  const [busy, setBusy] = useState(true)
  const [tick, setTick] = useState(0)
  const seq = useRef(0)
  const loadRef = useRef(load)
  loadRef.current = load
  useEffect(() => {
    const id = ++seq.current
    setBusy(true)
    loadRef.current().then(
      (data) => {
        if (id === seq.current) {
          setSt({ data, error: null, at: Date.now() })
          setBusy(false)
        }
      },
      (e) => {
        if (id === seq.current) {
          setSt({ data: null, error: describe(e), at: Date.now() })
          setBusy(false)
        }
      },
    )
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick])
  useEffect(() => {
    if (!every) return
    const t = window.setInterval(() => setTick((x) => x + 1), every)
    return () => window.clearInterval(t)
  }, [every])
  const reload = useCallback(() => setTick((x) => x + 1), [])
  return { data: st.data, error: st.error, loading: busy && st.data === null && st.error === null, refreshing: busy && st.data !== null, updatedAt: st.at, reload }
}

// ── the ads service is optional ────────────────────────────────────────────

export const ADS_DOWN = 'The ads service is not available'

// adsCall turns "nobody is serving svc.v1.ads.*" (503) into one known
// message, so the page can show a calm unavailable state.
export function adsCall<T>(p: Promise<T>): Promise<T> {
  return p.catch((e) => {
    if (e instanceof ApiError && (e.code === 'unavailable' || e.status === 503 || e.status === 502)) throw new Error(ADS_DOWN)
    throw e
  })
}

// useFail shows an error as a toast, in words a person can use.
export function useFail(): (e: unknown) => void {
  const toast = useToast()
  const text = useErrorText()
  return useCallback((e: unknown) => toast('error', text(describe(e))), [toast, text])
}

// ── small views ────────────────────────────────────────────────────────────

// Meter: a labelled capacity bar. Turns warn at 80 % and danger when full.
export function Meter({ value, max, label }: { value: number; max: number; label: string }) {
  const pct = max > 0 ? Math.min(100, (100 * value) / max) : 0
  const tone = max > 0 && value >= max ? 'danger' : pct >= 80 ? 'warn' : 'ok'
  return (
    <div className="meter" role="progressbar" aria-valuemin={0} aria-valuemax={max} aria-valuenow={Math.min(value, max)} aria-label={label}>
      <div className={'meter-fill meter-' + tone} style={{ width: `${pct}%` }} />
    </div>
  )
}

// UserId: «user:900000002» shown as the bare number, in Mono, with a copy
// button (the whole id is what is copied).
export function UserId({ id }: { id: string }) {
  const { t } = useT()
  const bare = id.replace(/^user:/, '')
  return (
    <span className="uid">
      <code className="ltr">{bare}</code>
      <CopyButton value={bare} label={t('Copy user id')} />
    </span>
  )
}

// FilterChips: one choice out of a few, as pressable chips.
export function FilterChips({ items, value, onChange, label }: { items: { id: string; label: string; count?: number }[]; value: string; onChange: (id: string) => void; label: string }) {
  return (
    <div className="fchips" role="group" aria-label={label}>
      {items.map((it) => (
        <button key={it.id} type="button" className="fchip" aria-pressed={it.id === value} onClick={() => onChange(it.id)}>
          {it.label}
          {it.count !== undefined && <span className="fchip-n">{n(it.count)}</span>}
        </button>
      ))}
    </div>
  )
}

export type MenuItem = { key: string; label: string; icon?: ReactNode; onSelect?: () => void; href?: string; disabled?: boolean; reason?: string; danger?: boolean }

// ActionMenu: the «⋯» of a row. The list is placed with position:fixed so a
// table that clips its overflow cannot cut it off.
export function ActionMenu({ items, label }: { items: MenuItem[]; label: string }) {
  const [open, setOpen] = useState(false)
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null)
  const btn = useRef<HTMLSpanElement>(null)
  const list = useRef<HTMLDivElement>(null)
  const id = useId()

  const close = useCallback((back = false) => {
    setOpen(false)
    if (back) btn.current?.querySelector('button')?.focus()
  }, [])

  useEffect(() => {
    if (!open) return
    const place = () => {
      const r = btn.current?.getBoundingClientRect()
      const m = list.current
      if (!r || !m) return
      const w = m.offsetWidth
      const h = m.offsetHeight
      const rtl = document.documentElement.dir === 'rtl'
      let left = rtl ? r.left : r.right - w
      left = Math.max(8, Math.min(left, window.innerWidth - w - 8))
      let top = r.bottom + 4
      if (top + h > window.innerHeight - 8) top = Math.max(8, r.top - h - 4)
      setPos({ top, left })
    }
    place()
    list.current?.querySelector<HTMLElement>('[role="menuitem"]:not([aria-disabled="true"])')?.focus()
    const down = (e: MouseEvent) => {
      if (!list.current?.contains(e.target as Node) && !btn.current?.contains(e.target as Node)) close()
    }
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault()
        close(true)
      }
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault()
        const els = Array.from(list.current?.querySelectorAll<HTMLElement>('[role="menuitem"]:not([aria-disabled="true"])') ?? [])
        const i = els.indexOf(document.activeElement as HTMLElement)
        els[(i + (e.key === 'ArrowDown' ? 1 : -1) + els.length) % els.length]?.focus()
      }
    }
    document.addEventListener('mousedown', down)
    document.addEventListener('keydown', key)
    window.addEventListener('resize', place)
    window.addEventListener('scroll', place, true)
    return () => {
      document.removeEventListener('mousedown', down)
      document.removeEventListener('keydown', key)
      window.removeEventListener('resize', place)
      window.removeEventListener('scroll', place, true)
    }
  }, [open, close])

  return (
    <span className="amenu" ref={btn}>
      <IconButton icon={MoreHorizontal} label={label} variant="ghost" aria-haspopup="menu" aria-expanded={open} aria-controls={open ? id : undefined} onClick={() => setOpen((o) => !o)} />
      {open && (
        <div className="amenu-list" id={id} role="menu" aria-label={label} ref={list} style={pos ? { top: pos.top, left: pos.left } : { top: 0, left: 0, visibility: 'hidden' }}>
          {items.map((it) =>
            it.href && !it.disabled ? (
              <a key={it.key} role="menuitem" className="amenu-item" href={it.href} onClick={() => close()}>
                {it.icon}
                {it.label}
              </a>
            ) : (
              <button
                key={it.key}
                type="button"
                role="menuitem"
                className={'amenu-item' + (it.danger ? ' danger' : '')}
                aria-disabled={it.disabled || undefined}
                onClick={() => {
                  if (it.disabled) return
                  close()
                  it.onSelect?.()
                }}
              >
                {it.icon}
                <span>
                  {it.label}
                  {it.disabled && it.reason && <span className="amenu-reason">{it.reason}</span>}
                </span>
              </button>
            ),
          )}
        </div>
      )}
    </span>
  )
}

// ageHours: whole hours since an instant (for «waiting more than a day»).
export function ageHours(iso: string): number {
  const t = new Date(iso).getTime()
  return isNaN(t) ? 0 : (Date.now() - t) / 3_600_000
}
