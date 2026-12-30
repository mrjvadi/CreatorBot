// Saving, restoring and discarding drafts: what every editor of bot texts and
// buttons shares.

import { useState } from 'react'
import { Save } from 'lucide-react'
import { useT } from '../i18n'
import { Confirm } from '../ui/dialog'
import { useToast } from '../ui/toast'
import type { Preview, Revision, TextsApi, View } from './api'
import { changes, refusalText } from './edit'
import { plainText } from './TextEditor'
import type { useTexts } from './useTexts'

export function useSaving(api: TextsApi, view: View, texts: ReturnType<typeof useTexts>, label: (name: string) => string) {
  const { t } = useT()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function write(run: () => Promise<View>, done: string, keep: (key: string) => boolean) {
    setBusy(true)
    setError('')
    try {
      texts.setView(await run())
      texts.setDrafts((d) => Object.fromEntries(Object.entries(d).filter(([k]) => keep(k))))
      toast('ok', t(done))
    } catch (e) {
      setError(refusalText(e, t, label))
      texts.reload()
    } finally {
      setBusy(false)
    }
  }
  return {
    busy,
    error,
    write,
    save: () => void write(() => api.save(view.version, changes(texts.drafts)), 'Saved', () => false),
    restore: (key: string, rev: Revision) => void write(() => api.restore(view.version, key, rev.id), 'Saved', () => true),
    discard: () => {
      texts.setDrafts({})
      setError('')
    },
  }
}

type Saving = ReturnType<typeof useSaving>

/** True when a draft cannot be saved as it is. */
export function isBroken(preview: Preview | undefined, drafts: Record<string, unknown>): boolean {
  return Object.keys(preview?.problems ?? {}).length > 0 || Object.keys(drafts).some((k) => preview?.texts[k]?.problem || preview?.buttons[k]?.problem)
}

export function SaveBar({ saving, broken }: { saving: Saving; broken: boolean }) {
  const { t } = useT()
  return (
    <div className="savebar" role="status">
      <span className="savebar-msg"><span className="dot" /> {t('Not saved yet')}</span>
      <div className="savebar-actions">
        <button type="button" className="secondary" disabled={saving.busy} onClick={saving.discard}>
          {t('Discard')}
        </button>
        <button type="button" disabled={saving.busy || broken} onClick={saving.save}>
          <Save aria-hidden /> {saving.busy ? t('Saving…') : t('Save changes')}
        </button>
      </div>
    </div>
  )
}

type RestoreProps = {
  revision: Revision | undefined
  describe?: (value: string) => string
  label: (name: string) => string
  onClose: () => void
  onConfirm: (r: Revision) => void
}

export function RestoreConfirm({ revision, describe, label, onClose, onConfirm }: RestoreProps) {
  const { t } = useT()
  return (
    <Confirm
      open={!!revision}
      title={t('Restore this version?')}
      body={<bdi>{revision?.value ? (describe ?? ((v: string) => plainText(v, label)))(revision.value) : t('The default wording')}</bdi>}
      confirmLabel={t('Restore')}
      onClose={onClose}
      onConfirm={() => {
        onClose()
        if (revision) onConfirm(revision)
      }}
    />
  )
}
