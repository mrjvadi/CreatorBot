// Page structure: the title row, underline tabs and filter chips.

import { useEffect, useId, useRef, type KeyboardEvent, type ReactNode } from 'react'
import { m } from '../components/motion'
import { Button } from '../components/ui/button'
import { ChevronRight, type LucideIcon } from 'lucide-react'
import { Link, n } from '../lib'

/** Page title row: one title, at most one muted line, actions at the end. */
export function PageHead({ title, sub, children, back }: { title: string; sub?: ReactNode; children?: ReactNode; back?: { to: string; label: string } }) {
  return (
    <div className="page-head">
      <div>
        {back && (
          <Link to={back.to} className="back-link">
            <ChevronRight className="flip-ltr" aria-hidden /> {back.label}
          </Link>
        )}
        <h1>{title}</h1>
        {sub && <p className="sub">{sub}</p>}
      </div>
      {children && <div className="page-actions">{children}</div>}
    </div>
  )
}

/** Underline tabs for page sections. They scroll sideways on a phone and keep the chosen tab in view. */
export function Tabs<K extends string | number>({ tabs, value, onChange, label, sticky }: { tabs: { key: K; label: string; count?: number; icon?: LucideIcon }[]; value: K; onChange: (k: K) => void; label: string; sticky?: boolean }) {
  const ref = useRef<HTMLDivElement>(null)
  const indicator = useId()
  useEffect(() => {
    const el = ref.current?.querySelector<HTMLElement>('[aria-selected="true"]')
    el?.scrollIntoView({ block: 'nearest', inline: 'center' })
  }, [value])
  function onKey(e: KeyboardEvent) {
    const i = tabs.findIndex((x) => x.key === value)
    const dir = document.documentElement.dir === 'rtl' ? -1 : 1
    let next = i
    if (e.key === 'ArrowRight') next = i + dir
    else if (e.key === 'ArrowLeft') next = i - dir
    else if (e.key === 'Home') next = 0
    else if (e.key === 'End') next = tabs.length - 1
    else return
    e.preventDefault()
    const k = tabs[(next + tabs.length) % tabs.length]
    if (k) {
      onChange(k.key)
      ;(ref.current?.querySelectorAll<HTMLElement>('[role=tab]')[(next + tabs.length) % tabs.length])?.focus()
    }
  }
  return (
    <div className={'tabs' + (sticky ? ' sticky' : '')} role="tablist" aria-label={label} ref={ref} onKeyDown={onKey}>
      {tabs.map((x) => (
        <button key={String(x.key)} type="button" role="tab" aria-selected={x.key === value} tabIndex={x.key === value ? 0 : -1} onClick={() => onChange(x.key)}>
          {x.icon && <x.icon aria-hidden />}
          {x.label}
          {x.count !== undefined && <span className="count">{typeof x.count === 'number' ? n(x.count) : x.count}</span>}
          {x.key === value && <m.span layoutId={indicator} className="tab-indicator" aria-hidden />}
        </button>
      ))}
    </div>
  )
}

/** Filter chip with an optional count. */
export function Chip({ pressed, onClick, children, count }: { pressed: boolean; onClick: () => void; children: ReactNode; count?: number | string }) {
  return (
    <Button type="button" variant={pressed ? 'secondary' : 'outline'} size="sm" className="chip nil:rounded-full" aria-pressed={pressed} onClick={onClick}>
      {children}
      {count !== undefined && <span className="count">{typeof count === 'number' ? n(count) : count}</span>}
    </Button>
  )
}
