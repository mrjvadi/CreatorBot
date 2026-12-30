// Dialogs: Confirm (yes/no) and Prompt (one text field), both native <dialog>.

import { useEffect, useRef, useState, type ReactNode } from 'react'
import { AlertTriangle } from 'lucide-react'
import { useT } from '../i18n'
import { Field } from './form'

// Confirm is a native <dialog>: focus-trapped, escapable, styled once.
export function Confirm({
  open,
  title,
  body,
  confirmLabel,
  onConfirm,
  onClose,
  plain,
}: {
  open: boolean
  title: string
  body: ReactNode
  confirmLabel: string
  onConfirm: () => void
  onClose: () => void
  /** The action takes nothing away: no warning colour. */
  plain?: boolean
}) {
  const { t } = useT()
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (open && !d.open) d.showModal()
    if (!open && d.open) d.close()
  }, [open])
  return (
    <dialog ref={ref} onClose={onClose}>
      {!plain && (
        <div className="dlg-ico" aria-hidden>
          <AlertTriangle size={20} />
        </div>
      )}
      <h2>{title}</h2>
      <div className="muted small">{body}</div>
      <div className="actions">
        <button type="button" className="secondary" onClick={onClose}>
          {t('Cancel')}
        </button>
        <button type="button" className={plain ? '' : 'danger solid'} onClick={onConfirm}>
          {confirmLabel}
        </button>
      </div>
    </dialog>
  )
}

// Prompt is a dialog with one text field: a reason, a message.
export function Prompt({
  open,
  title,
  body,
  label,
  placeholder,
  multiline,
  confirmLabel,
  danger,
  onConfirm,
  onClose,
}: {
  open: boolean
  title: string
  body?: ReactNode
  label: string
  placeholder?: string
  multiline?: boolean
  confirmLabel: string
  danger?: boolean
  onConfirm: (value: string) => void
  onClose: () => void
}) {
  const { t } = useT()
  const ref = useRef<HTMLDialogElement>(null)
  const [value, setValue] = useState('')
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (open && !d.open) {
      setValue('')
      d.showModal()
    }
    if (!open && d.open) d.close()
  }, [open])
  return (
    <dialog ref={ref} onClose={onClose}>
      <h2>{title}</h2>
      {body && (
        <div className="muted small" style={{ marginBottom: 10 }}>
          {body}
        </div>
      )}
      <Field label={label}>
        {multiline ? (
          <textarea rows={4} value={value} placeholder={placeholder} onChange={(e) => setValue(e.target.value)} />
        ) : (
          <input value={value} placeholder={placeholder} onChange={(e) => setValue(e.target.value)} />
        )}
      </Field>
      <div className="actions">
        <button type="button" className="secondary" onClick={onClose}>
          {t('Cancel')}
        </button>
        <button type="button" className={danger ? 'danger' : ''} disabled={!!multiline && !value.trim()} onClick={() => onConfirm(value)}>
          {confirmLabel}
        </button>
      </div>
    </dialog>
  )
}
