import type { EntryDetail } from '../../../agentKnowledgeApi'
import { useT } from '../../../i18n'
import { when } from '../../../lib'
import { Card, CardHeader } from '../../../ui'
import { VERDICTS } from './knowledgeWords'
import { webAddress } from './rules'

export function EntrySources({ entry }: { entry: EntryDetail }) {
  const { t } = useT()
  return (
    <div className="agn-stack">
      <Card as="section">
        <CardHeader title={t('Sources')} />
        {entry.sources.length === 0 && <p className="agn-sub">{t('No source is recorded.')}</p>}
        <ul className="agn-list">
          {entry.sources.map((s, i) => {
            const url = webAddress(s.url)
            return (
              <li key={i}>
                {url ? <a href={url} target="_blank" rel="noreferrer noopener" dir="auto">{s.title || url}</a> : <span dir="auto">{s.title}</span>}
                <span className="agn-sub" dir="auto">{[s.publisher, s.date && when(s.date, 'date')].filter(Boolean).join(' · ')}</span>
                {s.quote && <q className="agn-quote" dir="auto">{s.quote}</q>}
              </li>
            )
          })}
        </ul>
      </Card>
      {entry.history.length > 0 && (
        <Card as="section">
          <CardHeader title={t('Earlier answers')} />
          <ul className="agn-list">
            {entry.history.map((h, i) => (
              <li key={i}>
                <span className="agn-sub">{when(h.checked_at, 'date')}{h.verdict && ' · ' + t(VERDICTS[h.verdict]?.label ?? h.verdict)}</span>
                <p className="agn-text" dir="auto">{h.answer}</p>
              </li>
            ))}
          </ul>
        </Card>
      )}
    </div>
  )
}
