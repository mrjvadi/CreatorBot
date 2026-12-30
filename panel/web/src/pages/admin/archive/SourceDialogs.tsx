import { useEffect, useState } from 'react'
import { archive, type Source } from '../../../archiveApi'
import { useT } from '../../../i18n'
import { Button, Dialog, Field, TextInput, useToast } from '../../../ui'
import { errorOf, useWrite } from './useWrite'

type Props = { open: boolean; source?: Source; onClose: () => void; onSaved: () => void }

// Add a source, or change its account and speed. The handle of an existing
// source stays (it is how the archive tells sources apart).
export function SourceDialog({ open, source, onClose, onSaved }: Props) {
  const { t } = useT()
  const toast = useToast()
  const w = useWrite()
  const [handle, setHandle] = useState('')
  const [account, setAccount] = useState('')
  const [rate, setRate] = useState('6')
  useEffect(() => {
    if (!open) return
    setHandle(source?.handle ?? '@')
    setAccount(source?.account ?? '')
    setRate(String(source?.rate_per_min ?? 6))
    w.clear()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, source])
  const rateN = Number(rate)
  const rateBad = !Number.isInteger(rateN) || rateN < 1 || rateN > 60
  const invalid = handle.trim().length < 3 || !handle.trim().startsWith('@') || !account.trim() || rateBad
  const save = async () => {
    const ok = await w.run('save', async () => {
      await archive.saveSource({ id: source?.id ?? 0, handle: handle.trim(), account: account.trim(), rate_per_min: rateN })
      toast('ok', source ? t('The source was saved') : t('The source was added'))
    })
    if (ok) {
      onSaved()
      onClose()
    }
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={source ? t('Edit the source') : t('Add a source')}
      actions={
        <>
          <Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button>
          <Button variant="primary" loading={w.busy === 'save'} disabled={invalid} onClick={save}>{t('Save')}</Button>
        </>
      }
    >
      <div className="ar-form">
        <Field label={t('Channel')} hint={t('A public channel name like @name. A private invite stays in the account policy, never here.')}>
          <TextInput ltr data-initial="" value={handle} disabled={!!source} onChange={(e) => setHandle(e.target.value)} autoComplete="off" />
        </Field>
        <Field label={t('Telegram account')} hint={t('The account that reads the channel; its name as in Telegram accounts.')}>
          <TextInput ltr value={account} onChange={(e) => setAccount(e.target.value)} autoComplete="off" />
        </Field>
        <Field label={t('Posts a minute')} hint={t('From 1 to 60. A lower speed is gentler on the account.')} error={rateBad ? t('Enter a number from 1 to 60') : null}>
          <TextInput ltr type="number" inputMode="numeric" min={1} max={60} value={rate} onChange={(e) => setRate(e.target.value)} />
        </Field>
        {errorOf(w.error, 'save') && <p className="ar-err" role="alert">{errorOf(w.error, 'save')}</p>}
      </div>
    </Dialog>
  )
}

// Where the walk back through older posts stops. The service takes a post
// number (the number in a post's link), not a date.
export function BackfillDialog({ open, source, onClose, onSaved }: Required<Pick<Props, 'source'>> & Omit<Props, 'source'>) {
  const { t } = useT()
  const toast = useToast()
  const w = useWrite()
  const [mode, setMode] = useState<'start' | 'post'>('start')
  const [post, setPost] = useState('')
  useEffect(() => {
    if (!open) return
    const until = source.backfill_until_id ?? 0
    setMode(until > 0 ? 'post' : 'start')
    setPost(until > 0 ? String(until) : '')
    w.clear()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, source])
  const postN = Number(post)
  const postBad = mode === 'post' && (!Number.isInteger(postN) || postN <= 0)
  const send = async (off: boolean) => {
    const ok = await w.run(off ? 'off' : 'go', async () => {
      await archive.backfill(source.id, mode === 'post' ? postN : 0, off)
      toast('ok', off ? t('The walk back was stopped') : t('The walk back is set'))
    })
    if (ok) {
      onSaved()
      onClose()
    }
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={t('Older posts of {handle}', { handle: source.handle })}
      actions={
        <>
          {source.backfill_active && <Button variant="ghost" loading={w.busy === 'off'} onClick={() => send(true)}>{t('Stop the walk back')}</Button>}
          <Button variant="primary" loading={w.busy === 'go'} disabled={postBad} onClick={() => send(false)}>{source.backfill_active ? t('Change') : t('Continue')}</Button>
        </>
      }
    >
      <div className="ar-form">
        <fieldset className="ar-choice">
          <legend>{t('How far back')}</legend>
          <label><input type="radio" name="bf" checked={mode === 'start'} onChange={() => setMode('start')} /> {t('to the first post of the channel')}</label>
          <label><input type="radio" name="bf" checked={mode === 'post'} onChange={() => setMode('post')} /> {t('to a post number')}</label>
        </fieldset>
        {mode === 'post' && (
          <Field label={t('Post number')} hint={t('The number at the end of the post’s link, for example t.me/channel/1200 is 1200. Dates are not supported yet.')} error={postBad ? t('Enter a post number') : null}>
            <TextInput ltr data-initial="" type="number" inputMode="numeric" min={1} value={post} onChange={(e) => setPost(e.target.value)} />
          </Field>
        )}
        {(errorOf(w.error, 'go') || errorOf(w.error, 'off')) && <p className="ar-err" role="alert">{errorOf(w.error, 'go') ?? errorOf(w.error, 'off')}</p>}
      </div>
    </Dialog>
  )
}
