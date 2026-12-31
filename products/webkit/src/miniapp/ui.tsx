// The parts every mini app screen is made of. They hold no sentences: the app
// passes its own.

import { useEffect, useRef, useState, type ButtonHTMLAttributes, type ReactNode } from 'react'
import { AlertCircle, Check, ChevronLeft, Copy, LoaderCircle, type LucideIcon } from 'lucide-react'
import { copyText } from './copy'
import { haptic } from './telegram'
import { Button as ShadcnButton } from '../components/ui/button'
import { Card as ShadcnCard } from '../components/ui/card'
import { m } from '../components/motion'

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & { variant?: 'primary' | 'secondary' | 'quiet' | 'danger'; busy?: boolean; icon?: LucideIcon; wide?: boolean }

export function Button({ variant = 'primary', busy, icon: Icon, wide, children, className = '', disabled, ...rest }: ButtonProps) {
  const shadcnVariant = variant === 'primary' ? 'default' : variant === 'secondary' ? 'outline' : variant === 'danger' ? 'destructive' : 'ghost'
  return (
    <ShadcnButton type="button" variant={shadcnVariant} size="lg" className={`m-btn m-btn-${variant}${wide ? ' m-wide' : ''} ${className}`} disabled={disabled || busy} aria-busy={busy || undefined} {...rest}>
      {busy ? <LoaderCircle className="spin" aria-hidden /> : Icon && <Icon aria-hidden />}
      {children}
    </ShadcnButton>
  )
}

/** Copies `text`. `compact` is a square icon button named by `label`. */
export function CopyButton({ text, label, done, compact, variant = 'secondary' }: { text: string; label: string; done: string; compact?: boolean; variant?: 'primary' | 'secondary' }) {
  const [copied, setCopied] = useState(false)
  const timer = useRef(0)
  useEffect(() => () => window.clearTimeout(timer.current), [])
  async function copy() {
    if (!(await copyText(text))) return
    haptic('success')
    setCopied(true)
    window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => setCopied(false), 1800)
  }
  const Icon = copied ? Check : Copy
  return (
    <>
      <button type="button" className={compact ? 'm-icon-btn' : `m-btn m-btn-${variant}`} onClick={copy} aria-label={compact ? label : undefined}>
        <Icon aria-hidden />
        {!compact && (copied ? done : label)}
      </button>
      <span className="sr-only" role="status">{copied ? done : ''}</span>
    </>
  )
}

export function Card({ children, className = '', title, action }: { children: ReactNode; className?: string; title?: ReactNode; action?: ReactNode }) {
  return (
    <ShadcnCard as="section" className={`m-card nil:gap-0 nil:py-0 ${className}`}>
      {(title || action) && (
        <header className="m-card-head">
          <h2>{title}</h2>
          {action}
        </header>
      )}
      {children}
    </ShadcnCard>
  )
}

/** A list row; with `onClick` it is a button with a chevron. */
export function Row({ icon: Icon, title, sub, extra, value, onClick, lead, tone = '' }: { icon?: LucideIcon; lead?: ReactNode; title: ReactNode; sub?: ReactNode; extra?: ReactNode; value?: ReactNode; onClick?: () => void; tone?: string }) {
  const body = (
    <>
      {lead ?? (Icon && <span className={`m-row-icon ${tone}`}><Icon aria-hidden /></span>)}
      <span className="m-row-main">
        <strong>{title}</strong>
        {sub && <span className="m-hint">{sub}</span>}
        {extra}
      </span>
      {value && <span className="m-row-value">{value}</span>}
      {onClick && <ChevronLeft className="m-chevron" aria-hidden />}
    </>
  )
  return onClick ? (
    <m.button type="button" className="m-row m-row-press" onClick={onClick} whileTap={{ scale: 0.99 }}>{body}</m.button>
  ) : (
    <div className="m-row">{body}</div>
  )
}

export type Tone = 'ok' | 'warn' | 'danger' | 'info' | 'muted'

export function Badge({ tone, children }: { tone: Tone; children: ReactNode }) {
  return <span className={`m-badge m-badge-${tone}`}>{children}</span>
}

export function Skeleton({ blocks = [96, 56, 56] }: { blocks?: number[] }) {
  return (
    <div className="m-stack" aria-busy="true">
      {blocks.map((h, i) => (
        <div key={i} className="m-skeleton" style={{ height: h }} />
      ))}
    </div>
  )
}

/** A screen-wide message: empty, failed, blocked. */
export function Message({ icon: Icon = AlertCircle, title, children, tone = '' }: { icon?: LucideIcon; title: string; children?: ReactNode; tone?: 'danger' | 'warn' | 'ok' | '' }) {
  return (
    <div className="m-message">
      <span className={`m-message-icon ${tone}`} aria-hidden><Icon /></span>
      <h2>{title}</h2>
      {children}
    </div>
  )
}

export function Alert({ tone = 'danger', children }: { tone?: 'danger' | 'warn' | 'ok' | 'info'; children: ReactNode }) {
  return (
    <div className={`m-alert m-alert-${tone}`} role={tone === 'danger' ? 'alert' : 'status'}>
      <AlertCircle aria-hidden />
      <div>{children}</div>
    </div>
  )
}

export type TabItem = { id: string; label: string; icon: LucideIcon }

export function TabBar({ items, active, onPick, label }: { items: TabItem[]; active: string; onPick: (id: string) => void; label: string }) {
  return (
    <nav className="m-tabs" aria-label={label}>
      {items.map(({ id, label: text, icon: Icon }) => (
        <button key={id} type="button" className={id === active ? 'on' : ''} aria-current={id === active ? 'page' : undefined} onClick={() => { if (id !== active) haptic('select'); onPick(id) }}>
          {id === active && <m.span layoutId="miniapp-tab-active" className="m-tab-pill" aria-hidden />}
          <Icon aria-hidden />
          <span>{text}</span>
        </button>
      ))}
    </nav>
  )
}

/** A usage ring; `percent` null is an unlimited plan. */
export function Ring({ percent, tone, size = 132, label, children }: { percent: number | null; tone: 'ok' | 'warn' | 'danger' | 'muted'; size?: number; label: string; children: ReactNode }) {
  const r = 44
  const c = 2 * Math.PI * r
  const used = percent === null ? 100 : Math.min(100, Math.max(0, percent))
  return (
    <div className={`m-ring m-ring-${tone}`} style={{ width: size, height: size }} role="img" aria-label={label}>
      <svg viewBox="0 0 100 100" aria-hidden>
        <circle cx="50" cy="50" r={r} className="m-ring-track" />
        {used > 0 && <circle cx="50" cy="50" r={r} className="m-ring-fill" strokeDasharray={`${(used / 100) * c} ${c}`} transform="rotate(-90 50 50)" />}
      </svg>
      <div className="m-ring-center">{children}</div>
    </div>
  )
}
