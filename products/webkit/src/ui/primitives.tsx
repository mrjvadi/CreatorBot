// shadcn/ui-style primitives for the bot panels, built on the kit's own
// semantic tokens (src/styles/tokens.css + cards.css). No new dependency:
// every panel imports the kit by alias, so a package here (motion included)
// would have to be installed by every consumer panel first. Motion is CSS
// (card-in stagger, hover lift, ViewTransition-safe keyframes in cards.css),
// which also honours prefers-reduced-motion through base.css.
//
// Card layout is the default way to show things in a panel: put items in a
// <CardGrid> (phone 1 column, tablet 2, desktop 3, wide 4) and each item in
// a <Card>. Label/value pairs go in <DetailList>/<DetailRow>: generous
// spacing, text wraps, nothing is cut off with an ellipsis.

import type { ButtonHTMLAttributes, HTMLAttributes, InputHTMLAttributes, ReactNode } from 'react'

const cx = (...parts: (string | false | undefined)[]) => parts.filter(Boolean).join(' ')

type Div = HTMLAttributes<HTMLDivElement>

/** Responsive side-by-side cards: 1 / 2 / 3 / 4 columns. `cols={2}` caps at two. */
export function CardGrid({ cols, className, ...rest }: Div & { cols?: 2 | 3 }) {
  return <div className={cx('card-grid', cols && `card-grid--${cols}`, className)} {...rest} />
}

export function Card({ className, interactive, ...rest }: Div & { interactive?: boolean }) {
  return <div className={cx('ui-card', interactive && 'ui-card--interactive', className)} {...rest} />
}

export function CardHeader({ className, ...rest }: Div) {
  return <div className={cx('ui-card-header', className)} {...rest} />
}

export function CardTitle({ className, ...rest }: HTMLAttributes<HTMLHeadingElement>) {
  return <h3 className={cx('ui-card-title', className)} {...rest} />
}

export function CardDescription({ className, ...rest }: HTMLAttributes<HTMLParagraphElement>) {
  return <p className={cx('ui-card-description', className)} {...rest} />
}

export function CardContent({ className, ...rest }: Div) {
  return <div className={cx('ui-card-content', className)} {...rest} />
}

export function CardFooter({ className, ...rest }: Div) {
  return <div className={cx('ui-card-footer', className)} {...rest} />
}

/** Trailing slot of a CardHeader (a badge, a switch, a menu button). */
export function CardAction({ className, ...rest }: Div) {
  return <div className={cx('ui-card-action', className)} {...rest} />
}

export type ButtonVariant = 'default' | 'secondary' | 'outline' | 'ghost' | 'danger' | 'link'
export type ButtonSize = 'sm' | 'default' | 'lg' | 'icon'

const buttonClass: Record<ButtonVariant, string> = {
  default: '',
  secondary: 'secondary',
  outline: 'secondary ui-btn--outline',
  ghost: 'ghost',
  danger: 'danger solid',
  link: 'linklike',
}

export function Button({
  variant = 'default',
  size = 'default',
  className,
  type = 'button',
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: ButtonVariant; size?: ButtonSize }) {
  return (
    <button
      type={type}
      className={cx('ui-btn', buttonClass[variant], size === 'sm' && 'sm', size === 'lg' && 'ui-btn--lg', size === 'icon' && 'icon', className)}
      {...rest}
    />
  )
}

export type BadgeVariant = 'default' | 'secondary' | 'outline' | 'ok' | 'warn' | 'danger' | 'info' | 'violet'

const badgeClass: Record<BadgeVariant, string> = {
  default: 'accent',
  secondary: '',
  outline: 'ui-badge--outline',
  ok: 'ok',
  warn: 'warn',
  danger: 'off',
  info: 'info',
  violet: 'violet',
}

export function Badge({ variant = 'default', className, ...rest }: HTMLAttributes<HTMLSpanElement> & { variant?: BadgeVariant }) {
  return <span className={cx('pill ui-badge', badgeClass[variant], className)} {...rest} />
}

export function Input({ className, ...rest }: InputHTMLAttributes<HTMLInputElement>) {
  return <input className={cx('ui-input', className)} {...rest} />
}

export function Separator({ className, ...rest }: HTMLAttributes<HTMLHRElement>) {
  return <hr className={cx('ui-separator', className)} {...rest} />
}

export type AlertVariant = 'error' | 'ok' | 'warn' | 'info'

export function Alert({ variant = 'info', className, ...rest }: Div & { variant?: AlertVariant }) {
  return <div role={variant === 'error' ? 'alert' : undefined} className={cx('notice ui-alert', `notice-${variant}`, className)} {...rest} />
}

export function AlertTitle({ className, ...rest }: Div) {
  return <div className={cx('ui-alert-title', className)} {...rest} />
}

export function AlertDescription({ className, ...rest }: Div) {
  return <div className={cx('ui-alert-description', className)} {...rest} />
}

/** One shimmering placeholder line; for a whole loading grid use Skeleton. */
export function SkeletonLine({ className, ...rest }: Div) {
  return <div aria-hidden className={cx('skeleton ui-skeleton-line', className)} {...rest} />
}

/** Label/value pairs, one generous row each; long values wrap, never cut. */
export function DetailList({ className, ...rest }: HTMLAttributes<HTMLDListElement>) {
  return <dl className={cx('detail-list', className)} {...rest} />
}

export function DetailRow({ label, children, className }: { label: ReactNode; children: ReactNode; className?: string }) {
  return (
    <div className={cx('detail-row', className)}>
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  )
}
