import { useEffect, useState } from 'react'
import { archive, type CatalogItem } from '../../../archiveApi'
import { useT } from '../../../i18n'
import { Button, Dialog, Field, Textarea, useToast } from '../../../ui'
import { errorOf, useWrite } from './useWrite'

const MAX_REASON = 200

export function WithdrawDialog({ item, onClose, onDone }: { item: CatalogItem | null; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const w = useWrite()
  const [reason, setReason] = useState('')
  const [touched, setTouched] = useState(false)
  useEffect(() => {
    setReason('')
    setTouched(false)
    w.clear()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [item])
  const blank = reason.trim() === ''
  const go = async () => {
    if (!item) return
    const ok = await w.run('withdraw', async () => {
      await archive.withdraw(item.asset, reason.trim())
      toast('ok', t('The file was withdrawn'))
    })
    if (ok) {
      onDone()
      onClose()
    }
  }
  return (
    <Dialog
      open={!!item}
      onClose={onClose}
      danger
      title={t('Withdraw from the catalog')}
      actions={
        <>
          <Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button>
          <Button variant="danger-solid" loading={w.busy === 'withdraw'} disabled={blank} onClick={go}>{t('Withdraw')}</Button>
        </>
      }
    >
      <p className="dlg-consequence">{t('Bots that use the archive hide this file the next time they sync. The file stays in the central group.')}</p>
      <Field label={t('Reason')} hint={t('At most 200 characters')} error={touched && blank ? t('Write the reason') : null}>
        <Textarea data-initial rows={3} maxLength={MAX_REASON} value={reason} onChange={(e) => { setReason(e.target.value); setTouched(true) }} />
      </Field>
      {errorOf(w.error, 'withdraw') && <p className="ar-err" role="alert">{errorOf(w.error, 'withdraw')}</p>}
    </Dialog>
  )
}
