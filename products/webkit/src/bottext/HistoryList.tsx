import { useT } from '../i18n'
import { n, when } from '../lib/format'
import { useLoad } from '../lib/load'
import { Notice, Skeleton } from '../ui/feedback'
import type { Revision, TextsApi } from './api'
import { plainText } from './TextEditor'

export function HistoryList({ api, itemKey, version, disabled, onRestore, label, describe }: { describe?: (value: string) => string; label: (name: string) => string; api: TextsApi; itemKey: string; version: number; disabled: boolean; onRestore: (r: Revision) => void }) {
  const { t } = useT()
  const [list, reload] = useLoad(() => api.history(itemKey), [api, itemKey, version])
  if (list.state === 'loading') return <Skeleton rows={3} />
  if (list.state === 'error') return <Notice kind="error" retry={reload}>{t(list.error)}</Notice>
  return (
    <section className="card">
      <h2>{t('History')}</h2>
      {disabled && <p className="hint">{t('Save or discard your changes before restoring.')}</p>}
      {list.data.items.length === 0 && <p className="hint">{t('Nothing has been changed yet.')}</p>}
      <ol className="bt-history">
        {list.data.items.map((r, i) => (
          <li key={r.id}>
            <div>
              <span className="hint">
                {when(r.at)} · {t('admin {id}', { id: n(r.actor, { useGrouping: false }) })}
              </span>
              <p dir="auto">{r.hidden ? t('Hidden') : r.value === null ? t('The default wording') : describe ? describe(r.value) : plainText(r.value, label)}</p>
            </div>
            {i > 0 && (
              <button type="button" className="secondary sm" disabled={disabled} onClick={() => onRestore(r)}>
                {t('Restore')}
              </button>
            )}
          </li>
        ))}
      </ol>
    </section>
  )
}
