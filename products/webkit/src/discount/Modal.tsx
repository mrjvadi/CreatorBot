// A form dialog: native <dialog>, focus-trapped and escapable, styled by the
// kit's dialog rules (a bottom sheet on a phone).
import { useEffect, useRef, type FormEvent, type ReactNode } from 'react'
import { Loader2 } from 'lucide-react'
import { useT } from '../i18n'
import './sales.css'

export function Modal({ open, title, children, submitLabel, busy, disabled, onSubmit, onClose, wide }: {
  open: boolean
  title: string
  children: ReactNode
  /** Omit for a read-only dialog (only «Close»). */
  submitLabel?: string
  busy?: boolean
  disabled?: boolean
  onSubmit?: () => void
  onClose: () => void
  wide?: boolean
}) {
  const { t } = useT()
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (open && !d.open) d.showModal()
    if (!open && d.open) d.close()
  }, [open])
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!busy) onSubmit?.()
  }
  return (
    <dialog ref={ref} onClose={onClose} className={wide ? 'sales-dialog wide' : 'sales-dialog'}>
      <form onSubmit={submit} className="modal-form">
        <h2>{title}</h2>
        <div className="modal-body">{open && children}</div>
        <div className="actions">
          <button type="button" className="secondary" onClick={onClose}>
            {submitLabel ? t('Cancel') : t('Close')}
          </button>
          {submitLabel && (
            <button type="submit" disabled={busy || disabled}>
              {busy && <Loader2 className="spin" />} {submitLabel}
            </button>
          )}
        </div>
      </form>
    </dialog>
  )
}
