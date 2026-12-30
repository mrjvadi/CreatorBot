import { useT } from '../i18n'
import { when } from '../lib'
import type { PayEvent } from './api'
import { eventLabel } from './words'

export function History({ events, payer }: { events: PayEvent[]; payer: number }) {
  const { t } = useT()
  if (events.length === 0) return null
  return (
    <section>
      <h3>{t('History')}</h3>
      <ol className="pay-history">
        {events.map((e, i) => (
          <li key={i}>
            <span>{t(eventLabel(e))}</span>
            <span className="muted small">
              {when(e.at)}
              {e.actor > 0 && e.actor !== payer ? ' · ' + t('by {user}', { user: e.actor }) : ''}
            </span>
          </li>
        ))}
      </ol>
    </section>
  )
}
