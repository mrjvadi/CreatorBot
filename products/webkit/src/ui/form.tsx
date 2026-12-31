// Form controls: labelled field and the switch (shadcn/ui Switch on Radix,
// same API as before: checked, onChange, label, hint, compact).

import { useId, type ReactNode } from 'react'
import { Switch as SwitchRoot } from '../components/ui/switch'

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return (
    <label className="field">
      <span className="field-label">{label}</span>
      {children}
      {hint && <span className="hint">{hint}</span>}
    </label>
  )
}

export function Switch({
  checked,
  onChange,
  label,
  hint,
  disabled,
  compact,
  ariaLabel,
}: {
  checked: boolean
  onChange: (v: boolean) => void
  label?: string
  hint?: string
  disabled?: boolean
  compact?: boolean
  ariaLabel?: string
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
      <SwitchRoot id={id} aria-label={ariaLabel ?? label} checked={checked} disabled={disabled} onCheckedChange={onChange} />
    </div>
  )
}
