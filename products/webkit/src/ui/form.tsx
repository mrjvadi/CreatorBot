// Form controls: labelled field and the switch.

import { useId, type ReactNode } from 'react'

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
    <label className={'switch' + (disabled ? ' disabled' : '') + (compact ? ' compact' : '')} htmlFor={id}>
      {label !== undefined && (
        <span className="text">
          <span>{label}</span>
          {hint && <span className="hint">{hint}</span>}
        </span>
      )}
      <input id={id} type="checkbox" role="switch" aria-label={ariaLabel} checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
      <span className="knob" aria-hidden />
    </label>
  )
}
