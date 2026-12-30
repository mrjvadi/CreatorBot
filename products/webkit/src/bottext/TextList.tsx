import { AlertTriangle } from 'lucide-react'
import { useT } from '../i18n'
import type { View } from './api'
import type { Drafts, Selection } from './edit'

export function TextList({ view, drafts, selected, onSelect }: { view: View; drafts: Drafts; selected: Selection; onSelect: (s: Selection) => void }) {
  const { t } = useT()
  const groups = [...new Set(view.texts.map((x) => x.group))]
  return (
    <nav className="card pad-0 bt-list" aria-label={t('Messages')}>
      {groups.map((group) => (
        <div key={group}>
          <h3>{t(group)}</h3>
          <ul>
            {view.texts
              .filter((x) => x.group === group)
              .map((x) => (
                <li key={x.key}>
                  <button type="button" className="bt-item" aria-current={selected.kind === 'text' && selected.key === x.key ? 'true' : undefined} onClick={() => onSelect({ kind: 'text', key: x.key })}>
                    <span>{x.title}</span>
                    {drafts[x.key] ? (
                      <span className="pill warn">{t('Unsaved')}</span>
                    ) : x.failure ? (
                      <AlertTriangle className="bt-warn" role="img" aria-label={t('Could not be sent')} />
                    ) : x.value !== null ? (
                      <span className="pill accent">{t('Changed')}</span>
                    ) : null}
                  </button>
                </li>
              ))}
          </ul>
        </div>
      ))}
    </nav>
  )
}
