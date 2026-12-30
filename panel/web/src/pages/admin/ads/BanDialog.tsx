import { useState } from 'react'
import { Ban as BanIcon } from 'lucide-react'
import { adminPublishers, type BanTarget } from '../../../publishersApi'
import { useT } from '../../../i18n'
import { Button, Dialog, Field, Switch, Textarea, useToast } from '../../../ui'
import { adsCall, useFail } from '../shared'

// Ban a user or a chat. «Void» decides what happens to what it has not been
// paid yet: voided, or held for the operator to decide.

export function BanDialog({ target, id, name, onClose, onDone }: { target: BanTarget; id: number; name: string; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const [reason, setReason] = useState('')
  const [voidIt, setVoid] = useState(false)
  const [busy, setBusy] = useState(false)
  async function ban() {
    setBusy(true)
    try {
      await adsCall(adminPublishers.ban(target, id, reason.trim(), voidIt))
      toast('ok', t('Banned'))
      onDone()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog
      open
      danger
      icon={BanIcon}
      onClose={onClose}
      title={target === 'chat' ? t('Ban this chat?') : t('Ban this user?')}
      actions={
        <>
          <Button variant="secondary" onClick={onClose} disabled={busy}>{t('Cancel')}</Button>
          <Button variant="danger-solid" loading={busy} onClick={() => void ban()}>{t('Ban')}</Button>
        </>
      }
    >
      <div className="stack-sm">
        <p>{target === 'chat' ? t('“{name}” gets no more posts and earns nothing.', { name }) : t('“{name}” no longer counts as a member for any payout.', { name })}</p>
        <Field label={t('Reason')} optional>
          <Textarea data-initial rows={2} value={reason} onChange={(e) => setReason(e.target.value)} />
        </Field>
        <Switch checked={voidIt} onChange={setVoid} label={t('Void unpaid earnings')} hint={t('Off: they are held for you to decide.')} />
      </div>
    </Dialog>
  )
}
