import type { ReactNode } from 'react'
import { Check } from 'lucide-react'
import { useT } from '../../i18n'
import { n } from '../../lib'
import '../../styles/pages/admin-money.css'

// The queue-card pattern shared by top-up requests and withdrawals: a head
// (title, status, age), a body, an optional three-step progress, and clearly
// labelled actions at the bottom.

export type StepState = 'done' | 'current' | 'todo'

export function Steps({ items, label }: { items: { label: string; state: StepState; hint?: string }[]; label: string }) {
  const { t } = useT()
  return (
    <ol className="qc-steps" aria-label={label}>
      {items.map((s, i) => (
        <li key={s.label} className={'qc-step qc-' + s.state} title={s.hint} aria-current={s.state === 'current' ? 'step' : undefined}>
          <span className="qc-step-dot" aria-hidden>{s.state === 'done' ? <Check /> : n(i + 1)}</span>
          <span>{s.label}</span>
          {s.state === 'done' && <span className="sr">{t('done')}</span>}
        </li>
      ))}
    </ol>
  )
}

export function QueueCard({ id, tone, head, steps, children, actions, className }: { id?: string; tone?: 'warn' | 'accent' | 'ok' | 'danger'; head: ReactNode; steps?: ReactNode; children?: ReactNode; actions?: ReactNode; className?: string }) {
  return (
    <article className={'qc' + (tone ? ' qc-t-' + tone : '') + (className ? ' ' + className : '')} aria-labelledby={id}>
      <header className="qc-head">{head}</header>
      {steps}
      {children}
      {actions && <div className="qc-actions">{actions}</div>}
    </article>
  )
}
