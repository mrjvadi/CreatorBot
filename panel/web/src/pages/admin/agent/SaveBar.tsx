import { useT } from '../../../i18n'
import { Button, Notice, useErrorText } from '../../../ui'
import type { FieldErrors } from './rules'

export type SaveState = {
  dirty: boolean
  busy: boolean
  conflict: boolean
  fields: FieldErrors
  failure: string | null
  save: () => unknown
  discard: () => void
  reload: () => void
}

// SaveBar stays at the foot of the window while there is something to save or
// to explain.
export function SaveBar({ state }: { state: SaveState }) {
  const { t } = useT()
  const words = useErrorText()
  const { dirty, busy, conflict, fields, failure, save, discard, reload } = state
  const wrong = Object.keys(fields).length > 0
  if (!dirty && !conflict && !failure) return null
  return (
    <div className="agn-save">
      {conflict && (
        <Notice tone="warn" action={<Button size="sm" variant="secondary" onClick={reload}>{t('Load the newest settings')}</Button>}>
          {t('Someone else changed these settings a moment ago. Nothing of yours was saved.')}
        </Notice>
      )}
      {failure && <Notice tone="error">{words(failure)}</Notice>}
      {wrong && <Notice tone="error">{t('Some values were not accepted. Check the fields marked in red.')}</Notice>}
      <div className="agn-save-row">
        <span className="agn-save-text">{t('You have unsaved changes')}</span>
        <Button variant="ghost" onClick={discard} disabled={busy}>{t('Discard changes')}</Button>
        <Button onClick={() => void save()} loading={busy} disabled={conflict || !dirty}>{t('Save')}</Button>
      </div>
    </div>
  )
}
