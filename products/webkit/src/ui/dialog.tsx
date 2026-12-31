// Dialogs: Confirm (yes/no) and Prompt (one text field), both native <dialog>.

import { useEffect, useRef, useState, type ReactNode } from 'react'
import { AlertTriangle } from 'lucide-react'
import { useT } from '../i18n'
import { Field } from './form'
import { Button } from '../components/ui/button'
import { Input } from '../components/ui/input'
import { m } from '../components/motion'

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
      <m.div initial={{ opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }}>
      {!plain && (
        <div className="dlg-ico" aria-hidden>
          <AlertTriangle size={20} />
        </div>
      )}
      <h2>{title}</h2>
      <div className="muted small">{body}</div>
      <div className="actions">
        <Button type="button" variant="outline" onClick={onClose}>
          {t('Cancel')}
        </Button>
        <Button type="button" variant={plain ? 'default' : 'destructive'} onClick={onConfirm}>
          {confirmLabel}
        </Button>
      </div>
      </m.div>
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
      <m.div initial={{ opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }}>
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
          <Input value={value} placeholder={placeholder} onChange={(e) => setValue(e.target.value)} />
        )}
      </Field>
      <div className="actions">
        <Button type="button" variant="outline" onClick={onClose}>
          {t('Cancel')}
        </Button>
        <Button type="button" variant={danger ? 'destructive' : 'default'} disabled={!!multiline && !value.trim()} onClick={() => onConfirm(value)}>
          {confirmLabel}
        </Button>
      </div>
      </m.div>
    </dialog>
  )
}
