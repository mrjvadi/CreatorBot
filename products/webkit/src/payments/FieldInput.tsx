// One labelled input with its help and its error beside it.
import { useId, type ReactNode } from 'react'
import { AlertCircle } from 'lucide-react'

type Props = {
  label: string
  hint?: ReactNode
  error?: string
  required?: boolean
  children: (props: { id: string; 'aria-invalid': boolean; 'aria-describedby': string | undefined }) => ReactNode
}

export function FieldInput({ label, hint, error, required, children }: Props) {
  const id = useId()
  const note = error || hint ? id + '-note' : undefined
  return (
    <div className="field">
      <label className="field-label" htmlFor={id}>
        {label}
        {required && <span className="pay-req" aria-hidden> *</span>}
      </label>
      {children({ id, 'aria-invalid': !!error, 'aria-describedby': note })}
      {error ? (
        <span className="field-error" id={note} role="alert">
          <AlertCircle aria-hidden /> {error}
        </span>
      ) : (
        hint && (
          <span className="hint" id={note}>
            {hint}
          </span>
        )
      )}
    </div>
  )
}
