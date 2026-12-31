// Shared UI kit of the console. Every screen is built from these; the kit page
// (#/__kit) renders each of them in every state. Spec: design-system/
// bot-platform-console/pages/components.md.

import {
  Children,
  cloneElement,
  createContext,
  isValidElement,
  useCallback,
  useContext,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ButtonHTMLAttributes,
  type InputHTMLAttributes,
  type KeyboardEvent,
  type ReactElement,
  type ReactNode,
  type SelectHTMLAttributes,
  type TextareaHTMLAttributes,
  type Ref,
} from 'react'
import { AlertTriangle, Check, CheckCircle2, ChevronLeft, ChevronRight, Circle, Copy, Inbox, Info, Loader2, Moon, Search, Sun, Trash2, TrendingDown, TrendingUp, X, XCircle, type LucideIcon, Eye, EyeOff } from 'lucide-react'
import { Card as CardRoot, CardHeader as CardHeaderRoot, CardTitle, CardDescription, CardAction } from './components/ui/card'
import { Button as ShadcnButton } from './components/ui/button'
import { Badge as ShadcnBadge } from './components/ui/badge'
import { Input as ShadcnInput } from './components/ui/input'
import { Switch as ShadcnSwitch } from './components/ui/switch'
import { Alert as ShadcnAlert, AlertDescription } from './components/ui/alert'
import { Skeleton as ShadcnSkeleton } from './components/ui/skeleton'
import { AnimatePresence } from 'motion/react'
import { m } from '@kit/components/motion'
import { hasKey, useT } from './i18n'
import { amount, Link, moneyPlain, n as fmtN, useMedia, when, whenFull, writeClipboard, type DateStyle } from './lib'

// ── theme ──────────────────────────────────────────────────────────────────
// light | dark | system. System follows the OS and is the default; a choice
// is remembered per browser. Both palettes are hand-picked sets in
// styles/tokens.css, not an inversion.

export type ThemeMode = 'light' | 'dark' | 'system'
const THEME_KEY = 'panel.theme'

function readMode(): ThemeMode {
  try {
    const saved = localStorage.getItem(THEME_KEY)
    if (saved === 'light' || saved === 'dark' || saved === 'system') return saved
  } catch {
    /* private mode */
  }
  return 'system'
}

type ThemeApi = { mode: ThemeMode; resolved: 'light' | 'dark'; setMode: (m: ThemeMode) => void; toggle: () => void }
const ThemeCtx = createContext<ThemeApi>({ mode: 'system', resolved: 'light', setMode: () => {}, toggle: () => {} })

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [mode, setModeState] = useState<ThemeMode>(readMode)
  const [os, setOs] = useState<'light' | 'dark'>(() => (window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'))
  useEffect(() => {
    const mq = window.matchMedia('(prefers-color-scheme: dark)')
    const on = () => setOs(mq.matches ? 'dark' : 'light')
    mq.addEventListener('change', on)
    return () => mq.removeEventListener('change', on)
  }, [])
  const resolved = mode === 'system' ? os : mode
  useEffect(() => {
    document.documentElement.dataset.theme = resolved
  }, [resolved])
  const setMode = useCallback((m: ThemeMode) => {
    try {
      localStorage.setItem(THEME_KEY, m)
    } catch {
      /* ignore */
    }
    setModeState(m)
  }, [])
  const value = useMemo<ThemeApi>(() => ({ mode, resolved, setMode, toggle: () => setMode(resolved === 'dark' ? 'light' : 'dark') }), [mode, resolved, setMode])
  return <ThemeCtx.Provider value={value}>{children}</ThemeCtx.Provider>
}

export function useTheme() {
  return useContext(ThemeCtx)
}

export function ThemeToggle() {
  const { t } = useT()
  const { resolved, toggle } = useTheme()
  const Icon = resolved === 'dark' ? Sun : Moon
  return <IconButton icon={Icon} label={resolved === 'dark' ? t('Light mode') : t('Dark mode')} variant="ghost" onClick={toggle} />
}

// ── buttons ────────────────────────────────────────────────────────────────

export type ButtonVariant = 'primary' | 'secondary' | 'ghost' | 'danger' | 'danger-solid'
type BtnBase = { variant?: ButtonVariant; size?: 'md' | 'sm'; block?: boolean }

function btnClass(v: ButtonVariant, size: 'md' | 'sm', extra?: string, block?: boolean) {
  return ['btn', 'btn-' + v, size === 'sm' && 'btn-sm', block && 'btn-block', extra].filter(Boolean).join(' ')
}

// Button: primary (max one per section), secondary, ghost, danger (text) and
// danger-solid (confirm dialogs only). `loading` keeps the label, shows a
// spinner and disables; `disabledReason` prints WHY it is disabled.
export function Button({
  variant = 'primary',
  size = 'md',
  block,
  loading,
  icon: Icon,
  disabledReason,
  disabled,
  className,
  children,
  type = 'button',
  ...rest
}: BtnBase & { loading?: boolean; icon?: LucideIcon; disabledReason?: string; ref?: Ref<HTMLButtonElement> } & ButtonHTMLAttributes<HTMLButtonElement>) {
  const reasonId = useId()
  const off = !!disabled || !!loading
  const shadcnVariant = variant === 'primary' ? 'default' : variant === 'secondary' ? 'outline' : variant === 'danger-solid' ? 'destructive' : 'ghost'
  const btn = (
    <ShadcnButton
      {...rest}
      type={type}
      data-ui="btn"
      variant={shadcnVariant}
      size={size === 'sm' ? 'sm' : 'default'}
      className={btnClass(variant, size, className, block)}
      disabled={off}
      aria-busy={loading || undefined}
      aria-describedby={disabled && disabledReason ? reasonId : rest['aria-describedby']}
    >
      {loading ? <Loader2 className="spin" aria-hidden /> : Icon ? <Icon aria-hidden /> : null}
      <span className="btn-label">{children}</span>
    </ShadcnButton>
  )
  if (disabled && disabledReason)
    return (
      <span className="btn-wrap">
        {btn}
        <span id={reasonId} className="btn-reason">
          {disabledReason}
        </span>
      </span>
    )
  return btn
}

// LinkButton: a navigation that looks like a button (renders <a>).
export function LinkButton({ to, href, variant = 'primary', size = 'md', block, icon: Icon, className, children, external }: BtnBase & { to?: string; href?: string; icon?: LucideIcon; className?: string; children: ReactNode; external?: boolean }) {
  const cls = btnClass(variant, size, className, block)
  const inner = (
    <>
      {Icon && <Icon aria-hidden />}
      <span className="btn-label">{children}</span>
    </>
  )
  const shadcnVariant = variant === 'primary' ? 'default' : variant === 'secondary' ? 'outline' : variant === 'danger-solid' ? 'destructive' : 'ghost'
  if (to !== undefined)
    return (
      <ShadcnButton asChild variant={shadcnVariant} size={size === 'sm' ? 'sm' : 'default'} className={cls}>
        <Link to={to}>{inner}</Link>
      </ShadcnButton>
    )
  return (
    <ShadcnButton asChild variant={shadcnVariant} size={size === 'sm' ? 'sm' : 'default'} className={cls}>
      <a href={href} {...(external ? { target: '_blank', rel: 'noreferrer noopener' } : {})}>
        {inner}
      </a>
    </ShadcnButton>
  )
}

// IconButton: icon only, so the accessible name is REQUIRED (`label`), also
// shown as a tooltip.
export function IconButton({ icon: Icon, label, variant = 'ghost', size = 'md', loading, className, type = 'button', ...rest }: { icon: LucideIcon; label: string; variant?: ButtonVariant; size?: 'md' | 'sm'; loading?: boolean } & Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'aria-label'>) {
  const shadcnVariant = variant === 'primary' ? 'default' : variant === 'secondary' ? 'outline' : variant === 'danger-solid' ? 'destructive' : 'ghost'
  return (
    <ShadcnButton {...rest} type={type} data-ui="btn" variant={shadcnVariant} size="icon" aria-label={label} title={label} aria-busy={loading || undefined} disabled={rest.disabled || loading} className={btnClass(variant, size, 'btn-icon' + (className ? ' ' + className : ''))}>
      {loading ? <Loader2 className="spin" aria-hidden /> : <Icon aria-hidden />}
    </ShadcnButton>
  )
}

// ── layout ─────────────────────────────────────────────────────────────────

// PageHeader: h1 (the shell moves focus to it on every route change), a
// one-line purpose and ONE primary action. `back` is the single back link
// that stands in for the trail on a phone.
export function PageHeader({ title, lead, action, back }: { title: ReactNode; lead?: ReactNode; action?: ReactNode; back?: { to: string; label: string } }) {
  const { t } = useT()
  return (
    <header className="page-head">
      <div>
        {back && (
          <nav className="crumbs" aria-label={back.label}>
            <Link to={back.to}>
              <ChevronRight size={16} className="flip-ltr" aria-hidden />
              <span>{t('Back to {page}', { page: back.label })}</span>
            </Link>
          </nav>
        )}
        <h1 tabIndex={-1}>{title}</h1>
        {lead && <p className="sub">{lead}</p>}
      </div>
      {action && <div className="ph-action">{action}</div>}
    </header>
  )
}

// Card is one level of box. Never put a Card inside a Card; inside use Section.
export function Card({ children, flush, className, as = 'div' }: { children: ReactNode; flush?: boolean; className?: string; as?: 'div' | 'section' | 'article' }) {
  return <CardRoot as={as} className={['card nil:gap-0 nil:py-0', flush && 'pad-0', className].filter(Boolean).join(' ')}>{children}</CardRoot>
}

export function CardHeader({ title, lead, action }: { title: ReactNode; lead?: ReactNode; action?: ReactNode }) {
  return (
    <CardHeaderRoot className="card-head nil:px-0">
      <div>
        <CardTitle as="h2">{title}</CardTitle>
        {lead && <CardDescription as="p" className="lead">{lead}</CardDescription>}
      </div>
      {action && <CardAction className="nil:contents">{action}</CardAction>}
    </CardHeaderRoot>
  )
}

// Section: heading + content on the page background or inside a card, divided
// by space and a hairline, never by another box.
export function Section({ title, lead, action, children }: { title?: ReactNode; lead?: ReactNode; action?: ReactNode; children: ReactNode }) {
  return (
    <section className="section">
      {(title || action) && (
        <div className="card-head">
          <div>
            {title && <h2>{title}</h2>}
            {lead && <p className="lead">{lead}</p>}
          </div>
          {action}
        </div>
      )}
      {children}
    </section>
  )
}

// Stat (KPI card): tinted card with an icon tile, label, value and a note.
// Optional: `tone` colours the card (blue default, violet, teal, amber, danger,
// plain), `delta` shows a change chip (ONLY pass it when the API gave a real
// previous value), `spark` is a node (the <Spark> chart, only with real
// history). Text values (a plan name) use `text`. With `to` the whole card is a link.
export type StatTone = 'blue' | 'violet' | 'teal' | 'amber' | 'danger' | 'plain'
export function Stat({ icon: Icon, label, value, note, text, to, tone = 'blue', delta, spark, children }: { icon?: LucideIcon; label: string; value?: ReactNode; note?: ReactNode; text?: boolean; to?: string; tone?: StatTone; delta?: { value: string; dir?: 'up' | 'down' | 'flat' }; spark?: ReactNode; children?: ReactNode }) {
  const inner = (
    <>
      {Icon && <span className="tile-icon"><Icon aria-hidden /></span>}
      <div className="tile-label">
        <span>{label}</span>
        {to && <ChevronLeft className="tile-go flip-ltr" aria-hidden />}
      </div>
      <div className={'tile-value' + (text ? ' is-text' : '')}>
        {children ?? value}
        {delta && <span className={'delta ' + (delta.dir ?? 'up')}>{delta.dir === 'down' ? <TrendingDown aria-hidden /> : delta.dir === 'flat' ? null : <TrendingUp aria-hidden />}{delta.value}</span>}
      </div>
      {note && <div className="tile-note">{note}</div>}
      {spark && <span className="tile-spark">{spark}</span>}
    </>
  )
  const cls = 'tile tile-' + tone
  return to ? (
    <Link to={to} className={cls}>
      {inner}
    </Link>
  ) : (
    <CardRoot className={cls + ' nil:gap-0 nil:py-0'}>{inner}</CardRoot>
  )
}

// ── chips ──────────────────────────────────────────────────────────────────

// Tones follow the bot's status dots: ok = green, warn = yellow, orange = orange,
// danger = red, neutral = grey (info stays blue for non-status notes).
export type Tone = 'neutral' | 'info' | 'ok' | 'warn' | 'orange' | 'danger'
const toneIcon: Record<Tone, LucideIcon> = { neutral: Circle, info: Info, ok: CheckCircle2, warn: AlertTriangle, orange: AlertTriangle, danger: XCircle }

// StatusChip: always icon + text + colour (colour is never the only signal).
export function StatusChip({ tone = 'neutral', icon, children }: { tone?: Tone; icon?: LucideIcon; children: ReactNode }) {
  const Icon = icon ?? toneIcon[tone]
  return (
    <ShadcnBadge variant="secondary" className={'chip chip-' + tone + ' nil:rounded-full nil:border-transparent'}>
      <Icon aria-hidden />
      {children}
    </ShadcnBadge>
  )
}

// Badge: a short label or count, no icon.
export function Badge({ tone = 'info', children }: { tone?: Tone; children: ReactNode }) {
  return <ShadcnBadge variant="secondary" className={'badge' + (tone === 'info' ? '' : ' badge-' + tone) + ' nil:rounded-full nil:border-transparent'}>{children}</ShadcnBadge>
}

// ── forms ──────────────────────────────────────────────────────────────────

// Field: visible label above, hint under, error replaces the hint (icon +
// text, aria-invalid, aria-describedby). Pass ONE control as the child; its
// id and ARIA wiring are added for you.
export function Field({ label, hint, error, required, optional, children }: { label: string; hint?: string; error?: string | null; required?: boolean; optional?: boolean; children: ReactNode }) {
  const { t } = useT()
  const id = useId()
  const hintId = id + '-hint'
  const errId = id + '-err'
  const only = Children.count(children) === 1 && isValidElement(children) ? (children as ReactElement<Record<string, unknown>>) : null
  const describedBy = error ? errId : hint ? hintId : undefined
  const controlId = only ? ((only.props.id as string | undefined) ?? id) : undefined
  const control = only ? cloneElement(only, { id: controlId, 'aria-describedby': describedBy, 'aria-invalid': error ? true : undefined }) : children
  return (
    <div className="field">
      <label className="field-label" htmlFor={controlId}>
        {label}
        {required && <span className="field-req">{t('(required)')}</span>}
        {optional && <span className="field-req">{t('(optional)')}</span>}
      </label>
      {control}
      {error ? (
        <span id={errId} className="field-error" role="alert">
          <XCircle aria-hidden />
          {error}
        </span>
      ) : (
        hint && (
          <span id={hintId} className="hint">
            {hint}
          </span>
        )
      )}
    </div>
  )
}

// FilePicker: a styled, keyboard-reachable file control. The real input stays
// in the DOM (visually hidden) so the label button, focus and screen readers
// work; shows the chosen name with a remove button.
export function FilePicker({ id, accept, file, onChange, 'aria-describedby': describedBy, 'aria-invalid': invalid }: { id?: string; accept?: string; file: File | null; onChange: (f: File | null) => void; 'aria-describedby'?: string; 'aria-invalid'?: boolean }) {
  const { t } = useT()
  const ref = useRef<HTMLInputElement>(null)
  return (
    <div className="filepick">
      <input ref={ref} id={id} type="file" className="filepick-input" accept={accept} aria-describedby={describedBy} aria-invalid={invalid} onChange={(e) => onChange(e.target.files?.[0] ?? null)} />
      <label htmlFor={id} className="btn btn-secondary btn-sm filepick-btn">{file ? t('Change picture') : t('Choose a picture')}</label>
      <span className="filepick-name" dir="auto">{file ? file.name : t('No picture chosen')}</span>
      {file && (
        <IconButton icon={Trash2} variant="danger" label={t('Remove picture')} onClick={() => { if (ref.current) ref.current.value = ''; onChange(null) }} />
      )}
    </div>
  )
}

// TextInput: 44px, 16px text (no iOS zoom). `ltr` for ids, domains, numbers.
export function TextInput({ ltr, className, ...rest }: { ltr?: boolean; ref?: Ref<HTMLInputElement> } & InputHTMLAttributes<HTMLInputElement>) {
  return <ShadcnInput {...rest} className={['input', ltr && 'input-ltr', className].filter(Boolean).join(' ')} {...(ltr ? { dir: 'ltr' } : {})} />
}

// SecretInput: a token or password with the show/hide button inside the field,
// at its right end (the value is left-to-right). Field's id and aria-* reach the
// input. An emptied field hides what is typed next.
export function SecretInput({ ref, className, value, ...rest }: { ref?: Ref<HTMLInputElement> } & InputHTMLAttributes<HTMLInputElement>) {
  const { t } = useT()
  const [shown, setShown] = useState(false)
  useEffect(() => {
    if (value === '') setShown(false)
  }, [value])
  return (
    <span className="secret" dir="ltr">
      <TextInput autoComplete="off" autoCapitalize="off" autoCorrect="off" spellCheck={false} {...rest} ltr className={className} value={value} ref={ref} type={shown ? 'text' : 'password'} />
      <IconButton icon={shown ? EyeOff : Eye} label={shown ? t('Hide') : t('Show')} aria-pressed={shown} disabled={rest.disabled} onClick={() => setShown((v) => !v)} />
    </span>
  )
}

export function Textarea(props: TextareaHTMLAttributes<HTMLTextAreaElement>) {
  return <textarea {...props} />
}

export function Select({ children, ...rest }: SelectHTMLAttributes<HTMLSelectElement>) {
  return <select {...rest}>{children}</select>
}

export function Switch({
  checked,
  onChange,
  label,
  hint,
  disabled,
  compact,
}: {
  checked: boolean
  onChange: (v: boolean) => void
  label?: string
  hint?: string
  disabled?: boolean
  compact?: boolean
}) {
  const id = useId()
  return (
    <div className={'switch' + (disabled ? ' disabled' : '') + (compact ? ' compact' : '')}>
      {label !== undefined && (
        <label className="text" htmlFor={id}>
          <span>{label}</span>
          {hint && <span className="hint">{hint}</span>}
        </label>
      )}
      <ShadcnSwitch id={id} aria-label={label} checked={checked} disabled={disabled} onCheckedChange={onChange} />
    </div>
  )
}

// SearchBox: debounced; `onSearch` fires 300ms after the last keystroke.
export function SearchBox({ value, onSearch, label, placeholder }: { value: string; onSearch: (q: string) => void; label?: string; placeholder?: string }) {
  const { t } = useT()
  const [v, setV] = useState(value)
  const timer = useRef(0)
  const input = useRef<HTMLInputElement>(null)
  useEffect(() => {
    window.clearTimeout(timer.current)
    setV(value)
  }, [value])
  useEffect(() => () => window.clearTimeout(timer.current), [])
  function change(next: string) {
    setV(next)
    window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => onSearch(next.trim()), 300)
  }
  return (
    <div className="searchbox" role="search">
      <Search aria-hidden />
      <input ref={input} type="search" value={v} aria-label={label ?? t('Search')} placeholder={placeholder ?? t('Search')} onChange={(e) => change(e.target.value)} />
      {v && (
        <IconButton
          className="searchbox-clear"
          icon={X}
          size="sm"
          label={t('Clear search')}
          onClick={() => {
            setV('')
            window.clearTimeout(timer.current)
            onSearch('')
            input.current?.focus()
          }}
        />
      )}
    </div>
  )
}

// ── copy ───────────────────────────────────────────────────────────────────

function useCopied(): [boolean, string, (v: string) => void] {
  const { t } = useT()
  const [done, setDone] = useState(false)
  const [say, setSay] = useState('')
  const timer = useRef(0)
  useEffect(() => () => window.clearTimeout(timer.current), [])
  const copy = useCallback(
    (value: string) => {
      void writeClipboard(value).then((ok) => {
        setDone(ok)
        setSay(ok ? t('Copied') : t('Could not copy; select the text and copy it by hand'))
        window.clearTimeout(timer.current)
        timer.current = window.setTimeout(() => {
          setDone(false)
          setSay('')
        }, 1500)
      })
    },
    [t],
  )
  return [done, say, copy]
}

// CopyField: one technical value, label above, value in Mono inside a
// read-only box, copy button at the inline-end; announces «کپی شد» politely.
export function CopyField({ label, value, copyLabel }: { label?: string; value: string; copyLabel?: string }) {
  const { t } = useT()
  const [done, say, copy] = useCopied()
  const name = copyLabel ?? (label ? t('Copy') + ' ' + label : t('Copy'))
  return (
    <div className="cf">
      {label && <span className="cf-label">{label}</span>}
      <div className="cf-box">
        <bdi dir="ltr" className="cf-value">
          {value}
        </bdi>
        <button type="button" data-ui="btn" className={'btn btn-secondary btn-icon cf-btn' + (done ? ' copied' : '')} aria-label={name} title={name} onClick={() => copy(value)}>
          {done ? <Check aria-hidden /> : <Copy aria-hidden />}
        </button>
      </div>
      <span className="sr" role="status" aria-live="polite">
        {say}
      </span>
    </div>
  )
}

// CopyButton: icon button that copies a value shown elsewhere (an id).
export function CopyButton({ value, label }: { value: string; label?: string }) {
  const { t } = useT()
  const [done, say, copy] = useCopied()
  return (
    <>
      <IconButton icon={done ? Check : Copy} label={label ?? t('Copy')} size="sm" variant="ghost" onClick={() => copy(value)} />
      <span className="sr" role="status" aria-live="polite">
        {say}
      </span>
    </>
  )
}

// ── values ─────────────────────────────────────────────────────────────────

// MoneyText: the number in tabular figures, the unit AFTER it, muted. The
// pair is an LTR island so «۴ TON» reads the same inside Persian text.
export function MoneyText({ minor, asset }: { minor: number | string; asset: string }) {
  return (
    <bdi dir="ltr" className="money num" aria-label={moneyPlain(minor, asset)}>
      <span>{amount(minor)}</span>
      <span className="unit">{asset}</span>
    </bdi>
  )
}

export function NumberText({ value, options }: { value: number; options?: Intl.NumberFormatOptions }) {
  return <span className="num">{fmtN(value, options)}</span>
}

// DateText: relative for the recent past/future («۳ روز دیگر»), a plain date
// otherwise; the full date and time is always in the title (hover/long-press).
export function DateText({ iso, style = 'smart' }: { iso: string | null | undefined; style?: DateStyle }) {
  if (!iso) return <span>—</span>
  return (
    <time dateTime={iso} title={whenFull(iso)}>
      {when(iso, style)}
    </time>
  )
}

// ── notice ─────────────────────────────────────────────────────────────────

export function Notice({
  tone = 'info',
  title,
  action,
  onDismiss,
  children,
}: {
  tone?: 'error' | 'ok' | 'warn' | 'info'
  title?: ReactNode
  action?: ReactNode
  onDismiss?: () => void
  children?: ReactNode
}) {
  const { t } = useT()
  const k = tone
  const Icon = k === 'error' ? XCircle : k === 'warn' ? AlertTriangle : k === 'info' ? Info : CheckCircle2
  return (
    <ShadcnAlert variant={k === 'error' ? 'destructive' : 'default'} className={`notice notice-${k}`} role={k === 'error' ? 'alert' : 'status'}>
      <Icon aria-hidden />
      <AlertDescription className="notice-body">
        {title && <strong className="notice-title">{title}</strong>}
        {children}
        {action && <div className="notice-actions">{action}</div>}
      </AlertDescription>
      {onDismiss && <IconButton className="notice-x nil:col-start-2 nil:justify-self-end" icon={X} size="sm" label={t('Dismiss')} onClick={onDismiss} />}
    </ShadcnAlert>
  )
}

// ── toasts ─────────────────────────────────────────────────────────────────
// Confirmations ('ok') vanish after 4 s. Errors stay 10 s and can be
// dismissed. A toast is never the ONLY place an error that needs action
// appears: pair it with a Notice or the field's own error.

type ToastKind = 'ok' | 'error' | 'info'
type ToastAction = { label: string; onClick: () => void }
type Toast = { id: number; kind: ToastKind; text: string; action?: ToastAction }
type Push = (kind: ToastKind, text: string, action?: ToastAction) => void
const ToastCtx = createContext<Push>(() => {})

export function ToastProvider({ children }: { children: ReactNode }) {
  const { t } = useT()
  const [toasts, setToasts] = useState<Toast[]>([])
  const seq = useRef(0)
  const drop = useCallback((id: number) => setToasts((l) => l.filter((x) => x.id !== id)), [])
  const push = useCallback<Push>(
    (kind, text, action) => {
      const id = ++seq.current
      setToasts((l) => [...l, { id, kind, text, action }])
      window.setTimeout(() => drop(id), kind === 'error' ? 10000 : 4000)
    },
    [drop],
  )
  return (
    <ToastCtx.Provider value={push}>
      {children}
      <div className="toasts" aria-live="polite" aria-relevant="additions">
        <AnimatePresence>
        {toasts.map((x) => {
          const Icon = x.kind === 'ok' ? CheckCircle2 : x.kind === 'error' ? XCircle : Info
          return (
            <m.div key={x.id} className={'toast ' + x.kind} role={x.kind === 'error' ? 'alert' : 'status'} initial={{ opacity: 0, y: 10, scale: 0.98 }} animate={{ opacity: 1, y: 0, scale: 1 }} exit={{ opacity: 0, y: 6, scale: 0.98 }}>
              <Icon aria-hidden />
              <span>{x.text}</span>
              {x.action && (
                <button
                  type="button"
                  data-ui="btn"
                  className="btn btn-ghost btn-sm toast-action"
                  onClick={() => {
                    x.action!.onClick()
                    drop(x.id)
                  }}
                >
                  {x.action.label}
                </button>
              )}
              <IconButton className="toast-x" icon={X} size="sm" label={t('Dismiss')} onClick={() => drop(x.id)} />
            </m.div>
          )
        })}
        </AnimatePresence>
      </div>
    </ToastCtx.Provider>
  )
}

export function useToast() {
  return useContext(ToastCtx)
}

// ── empty, error, skeleton ─────────────────────────────────────────────────

export function EmptyState({ icon: Icon = Inbox, title, children, action }: { icon?: LucideIcon; title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <CardRoot className="empty-state nil:gap-0 nil:py-0">
      <span className="empty-icon">
        <Icon aria-hidden />
      </span>
      <h3>{title}</h3>
      {children && <p>{children}</p>}
      {action && <div className="empty-action">{action}</div>}
    </CardRoot>
  )
}

// useErrorText turns whatever a load returned into a sentence a person can
// use. Only messages the dictionary knows are shown; anything else (raw
// server text, English) becomes the generic sentence and the detail goes to
// the console.
export function useErrorText(): (raw: string | undefined | null) => string {
  const { t } = useT()
  return useCallback(
    (raw) => {
      if (raw && hasKey(raw)) return t(raw)
      if (raw) console.error('[panel] unmapped error:', raw)
      return t('Something went wrong. Try again.')
    },
    [t],
  )
}

export function ErrorState({ error, onRetry, title }: { error?: string | null; onRetry?: () => void; title?: string }) {
  const { t } = useT()
  const text = useErrorText()
  return (
    <CardRoot className="error-state nil:gap-0 nil:py-0" role="alert">
      <span className="empty-icon">
        <AlertTriangle aria-hidden />
      </span>
      {title && <h3>{title}</h3>}
      <p>{text(error)}</p>
      {onRetry && (
        <Button variant="secondary" onClick={onRetry}>
          {t('Try again')}
        </Button>
      )}
    </CardRoot>
  )
}

// Skeletons show after 150 ms (no flash on fast loads) but reserve their
// height from the first frame so nothing jumps. They also mark <main> busy.
function SkeletonShell({ children, label }: { children: ReactNode; label?: string }) {
  const { t } = useT()
  const [ready, setReady] = useState(false)
  useEffect(() => {
    const id = window.setTimeout(() => setReady(true), 150)
    const main = document.getElementById('main')
    main?.setAttribute('aria-busy', 'true')
    return () => {
      window.clearTimeout(id)
      main?.removeAttribute('aria-busy')
    }
  }, [])
  return (
    <div className={'skel-wrap' + (ready ? '' : ' pending')} role="status" aria-label={label ?? t('Loading')}>
      {children}
    </div>
  )
}

const bar = (w: string, key?: number) => <ShadcnSkeleton key={key} className="skeleton" style={{ width: w }} />

function SkeletonList({ rows = 5 }: { rows?: number }) {
  return (
    <SkeletonShell>
      <div className="stack-sm">
        {Array.from({ length: rows }, (_, i) => (
          <ShadcnSkeleton key={i} className="skeleton skel-row" />
        ))}
      </div>
    </SkeletonShell>
  )
}
function SkeletonTiles({ count = 4 }: { count?: number }) {
  return (
    <SkeletonShell>
      <div className="skel-tiles">
        {Array.from({ length: count }, (_, i) => (
          <ShadcnSkeleton key={i} className="skeleton skel-tile" />
        ))}
      </div>
    </SkeletonShell>
  )
}
function SkeletonForm({ fields = 3 }: { fields?: number }) {
  return (
    <SkeletonShell>
      <div className="card stack-sm">
        {Array.from({ length: fields }, (_, i) => (
          <div key={i} className="stack-sm">
            {bar('30%')}
            <ShadcnSkeleton className="skeleton skel-input" />
          </div>
        ))}
      </div>
    </SkeletonShell>
  )
}
function SkeletonPage() {
  return (
    <SkeletonShell>
      <div className="stack">
        <ShadcnSkeleton className="skeleton skel-h1" />
        <div className="skel-tiles">
          {[0, 1, 2].map((i) => (
            <ShadcnSkeleton key={i} className="skeleton skel-tile" />
          ))}
        </div>
        <div className="stack-sm">
          {[0, 1, 2].map((i) => (
            <ShadcnSkeleton key={i} className="skeleton skel-row" />
          ))}
        </div>
      </div>
    </SkeletonShell>
  )
}
// Skeleton.List/Tiles/Form/Page mimic the real shape of a screen.
export const Skeleton = { List: SkeletonList, Tiles: SkeletonTiles, Form: SkeletonForm, Page: SkeletonPage }

// ── dialog ─────────────────────────────────────────────────────────────────

// Dialog is a native <dialog>: modal, focus-trapped, Esc closes, focus
// returns to the opener. Put `data-initial` on the element that should
// receive focus first (the safe button of a destructive confirm, the input
// of a prompt).
export function Dialog({ open, onClose, title, icon: Icon, danger, children, actions }: { open: boolean; onClose: () => void; title: ReactNode; icon?: LucideIcon; danger?: boolean; children?: ReactNode; actions?: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null)
  const titleId = useId()
  const { t } = useT()
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (open && !d.open) {
      d.showModal()
      d.querySelector<HTMLElement>('[data-initial]')?.focus()
    }
    if (!open && d.open) d.close()
  }, [open])
  return (
    <dialog ref={ref} aria-labelledby={titleId} onClose={onClose} onClick={(e) => e.target === e.currentTarget && onClose()}>
      <m.div className="dlg-inner" initial={{ opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }}>
        <div className="dlg-head">
          {Icon && (
            <span className={'dlg-icon' + (danger ? ' danger' : '')}>
              <Icon aria-hidden />
            </span>
          )}
          <h2 id={titleId}>{title}</h2>
          <button type="button" className="dlg-x" aria-label={t('Close')} title={t('Close')} onClick={onClose}>
            <X aria-hidden />
          </button>
        </div>
        {children && <div className="dlg-body">{children}</div>}
        {actions && <div className="actions">{actions}</div>}
      </m.div>
    </dialog>
  )
}

// Confirm: names the action on the button, says the consequence first, shows
// a busy state, and for destructive actions starts on the safe button.
// `typeToConfirm` asks for a word before an irreversible delete.
export function Confirm({
  open,
  title,
  body,
  consequence,
  confirmLabel,
  danger = true,
  busy,
  typeToConfirm,
  onConfirm,
  onClose,
}: {
  open: boolean
  title: ReactNode
  body?: ReactNode
  consequence?: ReactNode
  confirmLabel: string
  danger?: boolean
  busy?: boolean
  typeToConfirm?: string
  onConfirm: () => void
  onClose: () => void
}) {
  const { t } = useT()
  const [typed, setTyped] = useState('')
  useEffect(() => {
    if (open) setTyped('')
  }, [open])
  const blocked = !!typeToConfirm && typed.trim() !== typeToConfirm
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={title}
      danger={danger}
      icon={danger ? AlertTriangle : Info}
      actions={
        <>
          <button type="button" data-ui="btn" className="btn btn-secondary" data-initial={danger ? '' : undefined} onClick={onClose}>
            {t('Cancel')}
          </button>
          <Button variant={danger ? 'danger-solid' : 'primary'} loading={busy} disabled={blocked} onClick={onConfirm} data-initial={danger ? undefined : ''}>
            {confirmLabel}
          </Button>
        </>
      }
    >
      {consequence && <p className="dlg-consequence">{consequence}</p>}
      {body}
      {typeToConfirm && (
        <Field label={t('Type {word} to confirm', { word: typeToConfirm })}>
          <TextInput ltr value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" />
        </Field>
      )}
    </Dialog>
  )
}

// Prompt: a dialog with one field (a reason, a number). `validate` returns
// the message to show, or null when the value is fine.
export function Prompt({
  open,
  title,
  body,
  label,
  placeholder,
  multiline,
  type,
  inputMode,
  ltr,
  validate,
  confirmLabel,
  danger,
  busy,
  onConfirm,
  onClose,
}: {
  open: boolean
  title: string
  body?: ReactNode
  label: string
  placeholder?: string
  multiline?: boolean
  type?: string
  inputMode?: InputHTMLAttributes<HTMLInputElement>['inputMode']
  ltr?: boolean
  validate?: (v: string) => string | null
  confirmLabel: string
  danger?: boolean
  busy?: boolean
  onConfirm: (value: string) => void
  onClose: () => void
}) {
  const { t } = useT()
  const [value, setValue] = useState('')
  const [touched, setTouched] = useState(false)
  useEffect(() => {
    if (open) {
      setValue('')
      setTouched(false)
    }
  }, [open])
  const error = validate ? validate(value) : null
  const empty = !!multiline && !value.trim()
  function submit() {
    setTouched(true)
    if (error || empty) return
    onConfirm(value)
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={title}
      danger={danger}
      actions={
        <>
          <button type="button" data-ui="btn" className="btn btn-secondary" onClick={onClose}>
            {t('Cancel')}
          </button>
          <Button variant={danger ? 'danger-solid' : 'primary'} loading={busy} onClick={submit}>
            {confirmLabel}
          </Button>
        </>
      }
    >
      {body && <div style={{ marginBottom: 12 }}>{body}</div>}
      <Field label={label} error={touched ? error : null}>
        {multiline ? (
          <textarea data-initial rows={4} value={value} placeholder={placeholder} onChange={(e) => setValue(e.target.value)} />
        ) : (
          <TextInput data-initial="" ltr={ltr} type={type} inputMode={inputMode} value={value} placeholder={placeholder} onChange={(e) => setValue(e.target.value)} onKeyDown={(e) => e.key === 'Enter' && submit()} />
        )}
      </Field>
    </Dialog>
  )
}

// ── tabs ───────────────────────────────────────────────────────────────────

type TabItem = { id: string; label: ReactNode }

// Tabs: in-page tabs (role=tablist, arrow keys). For routed sub-navigation
// use NavTabs.
// useTabStrip: brings the active tab into view when the strip mounts or the
// active tab changes, and hides the edge fade once the end is reached.
function useTabStrip() {
  const root = useRef<HTMLDivElement | null>(null)
  const sync = useCallback(() => {
    const el = root.current
    const sc = el?.querySelector<HTMLElement>('.tabs-scroll')
    if (!el || !sc) return
    el.classList.toggle('no-end', Math.abs(sc.scrollLeft) + sc.clientWidth >= sc.scrollWidth - 2)
  }, [])
  useEffect(() => {
    const el = root.current
    const sc = el?.querySelector<HTMLElement>('.tabs-scroll')
    if (!el || !sc) return
    const on = sc.querySelector<HTMLElement>('[aria-selected="true"], [aria-current="page"]')
    if (on) {
      const a = on.getBoundingClientRect()
      const b = sc.getBoundingClientRect()
      sc.scrollLeft += a.left + a.width / 2 - (b.left + b.width / 2)
    }
    sync()
    sc.addEventListener('scroll', sync, { passive: true })
    window.addEventListener('resize', sync)
    return () => {
      sc.removeEventListener('scroll', sync)
      window.removeEventListener('resize', sync)
    }
  })
  return root
}

export function Tabs({ items, value, onChange, label }: { items: TabItem[]; value: string; onChange: (id: string) => void; label: string }) {
  const indicator = useId()
  const refs = useRef<Record<string, HTMLButtonElement | null>>({})
  function key(e: KeyboardEvent, i: number) {
    const rtl = document.documentElement.dir === 'rtl'
    const next = e.key === (rtl ? 'ArrowLeft' : 'ArrowRight') ? i + 1 : e.key === (rtl ? 'ArrowRight' : 'ArrowLeft') ? i - 1 : e.key === 'Home' ? 0 : e.key === 'End' ? items.length - 1 : null
    if (next === null) return
    e.preventDefault()
    const it = items[(next + items.length) % items.length]!
    onChange(it.id)
    refs.current[it.id]?.focus()
  }
  const root = useTabStrip()
  return (
    <div className="tabs" ref={root}>
      <div className="tabs-scroll" role="tablist" aria-label={label}>
        {items.map((it, i) => (
          <button
            key={it.id}
            ref={(el) => {
              refs.current[it.id] = el
            }}
            type="button"
            data-ui="tab"
            role="tab"
            className="tab"
            aria-selected={it.id === value}
            tabIndex={it.id === value ? 0 : -1}
            onClick={() => onChange(it.id)}
            onKeyDown={(e) => key(e, i)}
          >
            {it.label}
            {it.id === value && <m.span layoutId={indicator} className="tab-indicator" aria-hidden />}
          </button>
        ))}
      </div>
    </div>
  )
}

export function NavTabs({ items, label }: { items: { to: string; label: ReactNode; active: boolean }[]; label: string }) {
  const indicator = useId()
  const root = useTabStrip()
  return (
    <nav className="tabs" aria-label={label} ref={root as never}>
      <div className="tabs-scroll">
        {items.map((it) => (
          <Link key={it.to} to={it.to} className="tab" current={it.active}>
            {it.label}
            {it.active && <m.span layoutId={indicator} className="tab-indicator" aria-hidden />}
          </Link>
        ))}
      </div>
    </nav>
  )
}

// ── data table ─────────────────────────────────────────────────────────────

export type Column<T> = {
  key: string
  header: ReactNode
  cell: (row: T) => ReactNode
  /** the row's name: first line of its card on a phone */
  primary?: boolean
  /** shown beside the primary text on a phone */
  status?: boolean
  nowrap?: boolean
  align?: 'end'
  /** left out of the phone card */
  hideOnCard?: boolean
}

// a card row whose value is empty is left out of the phone card
function blankCell(v: ReactNode): boolean {
  if (v === null || v === undefined || v === false || v === '' || v === '—') return true
  if (isValidElement(v)) { const c = (v.props as { children?: ReactNode }).children; return c === '—' }
  return false
}

// DataTable: a real <table> from 960px, a card list below (primary + status
// on line one, up to three meta values on line two, actions at the end).
// One implementation, no horizontal scroll.
export function DataTable<T>({
  columns,
  rows,
  rowKey,
  caption,
  actions,
  href,
  empty,
  toolbar,
  footer,
  rowClass,
  actionsAt = 'bottom',
  pending = false,
}: {
  columns: Column<T>[]
  rows: T[]
  rowKey: (row: T) => string
  caption: string
  pending?: boolean
  actions?: (row: T) => ReactNode
  href?: (row: T) => string
  empty?: ReactNode
  toolbar?: ReactNode
  footer?: ReactNode
  /** lane B: extra class for a row/card (a tint for failed or held rows) */
  rowClass?: (row: T) => string | undefined
  /** phone card: actions on the title line (quiet icon actions) or in a row at the bottom */
  actionsAt?: 'end' | 'bottom'
}) {
  const { t } = useT()
  const wide = useMedia('(min-width: 960px)')
  const primary = columns.find((c) => c.primary) ?? columns[0]!
  const status = columns.find((c) => c.status)
  const meta = columns.filter((c) => c !== primary && c !== status && !c.hideOnCard)
  return (
    <div className="dt-wrap">
      {toolbar && <div className="toolbar">{toolbar}</div>}
      <div className="dt-results" aria-busy={pending}>
      {pending ? <div className="dt-loading"><Skeleton.List rows={4} /></div> : rows.length === 0 ? (
        <div className="dt-empty">{empty}</div>
      ) : wide ? (
        <table className="dt">
          <caption className="sr">{caption}</caption>
          <thead>
            <tr>
              {columns.map((c) => (
                <th key={c.key} scope="col" className={c.align === 'end' ? 'num' : undefined}>
                  {c.header}
                </th>
              ))}
              {actions && (
                <th scope="col" className="dt-actions">
                  <span className="sr">{t('Actions')}</span>
                </th>
              )}
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={rowKey(r)} className={rowClass?.(r)}>
                {columns.map((c, i) => {
                  const body = c.cell(r)
                  return (
                    <td key={c.key} className={[c.nowrap && 'nowrap', c.align === 'end' && 'num'].filter(Boolean).join(' ') || undefined}>
                      {href && i === 0 ? <Link to={href(r)}>{body}</Link> : body}
                    </td>
                  )
                })}
                {actions && <td className="dt-actions">{actions(r)}</td>}
              </tr>
            ))}
          </tbody>
        </table>
      ) : (
        <ul className="dt-cards" aria-label={caption}>
          {rows.map((r) => {
            const rowsOf = meta.map((c) => ({ c, v: c.cell(r) })).filter((x) => !blankCell(x.v))
            const act = actions ? actions(r) : null
            return (
              <li key={rowKey(r)} className={'dt-card' + (rowClass?.(r) ? ' ' + rowClass(r) : '')}>
                <div className="dt-card-main">
                  <div className="dt-line1">
                    <span className="dt-primary">{href ? <Link to={href(r)}>{primary.cell(r)}</Link> : primary.cell(r)}</span>
                    {status && status.cell(r)}
                    {act && actionsAt === 'end' && <div className="dt-card-actions is-end">{act}</div>}
                  </div>
                  {rowsOf.length > 0 && (
                    <dl className="dt-rows">
                      {rowsOf.map(({ c, v }) => (
                        <div key={c.key}><dt>{c.header}</dt><dd>{v}</dd></div>
                      ))}
                    </dl>
                  )}
                </div>
                {act && actionsAt !== 'end' && <div className="dt-card-actions">{act}</div>}
              </li>
            )
          })}
        </ul>
      )}
      </div>
      {!pending && footer}
    </div>
  )
}

// Pagination: «۱۱ تا ۲۰ از ۴۳» with previous/next. `page` starts at 1.
export function Pagination({ page, pageSize, total, onPage }: { page: number; pageSize: number; total: number; onPage: (p: number) => void }) {
  const { t } = useT()
  const pages = Math.max(1, Math.ceil(total / pageSize))
  if (total <= pageSize) return null
  const from = (page - 1) * pageSize + 1
  const to = Math.min(total, page * pageSize)
  return (
    <nav className="pager" aria-label={t('Page {page} of {pages}', { page: fmtN(page), pages: fmtN(pages) })}>
      <span>{t('{from}–{to} of {total}', { from: fmtN(from), to: fmtN(to), total: fmtN(total) })}</span>
      <div className="pager-btns">
        <IconButton icon={ChevronRight} className="flip-ltr" variant="secondary" label={t('Previous page')} disabled={page <= 1} onClick={() => onPage(page - 1)} />
        <IconButton icon={ChevronLeft} className="flip-ltr" variant="secondary" label={t('Next page')} disabled={page >= pages} onClick={() => onPage(page + 1)} />
      </div>
    </nav>
  )
}
