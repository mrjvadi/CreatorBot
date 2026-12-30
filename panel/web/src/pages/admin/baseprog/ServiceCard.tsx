import { Activity, Boxes, Tag } from 'lucide-react'
import type { ApiOffer } from '../../../api'
import type { ServiceAccess } from '../../../baseProgAccessApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { StatusChip } from '../../../ui'
import { AccessControls } from './AccessControls'
import { OfferEditor } from './OfferEditor'

const descriptions: Readonly<Partial<Record<string, string>>> = {
  currency: "Exchange rates and digital asset prices, with price history.",
  weather: "Current weather, forecasts and air quality by location.",
  news: "Browse recent news and search articles by topic.",
  cdn: "Manage stored media and fetch files from external sources.",
  translation: "Translate text, detect its language and list supported languages.",
  dictionary: "Look up word meanings and find related entries.",
  music: "Discover music releases, recordings and artists.",
  telegram: "Send Telegram notifications for currency events.",
  movies: "Browse new, upcoming and trending movies.",
  fortune: "Read a Hafez fortune or receive a daily selection.",
  chart: "Generate chart images from time-series data.",
  jokes: "Get random jokes and search by category or keyword.",
}

type Props = { service: ServiceAccess; offer?: ApiOffer | null; offers: boolean; canEdit: boolean; onChange: () => void }

export function ServiceCard({ service, offer, offers, canEdit, onChange }: Props) {
  const { t } = useT()
  const known = descriptions[service.name]
  return (
    <article className="bp-card">
      <header className="bp-head">
        <span className="bp-tile"><Boxes aria-hidden /></span>
        <div className="bp-title">
          <h2><bdi>{service.title}</bdi></h2>
          <span className="bp-ver"><bdi dir="ltr" className="mono">{[service.name, ...service.versions].join(' · ')}</bdi></span>
        </div>
        <StatusChip tone={service.instances > 0 ? 'ok' : 'neutral'} icon={Activity}>
          {service.instances > 0 ? t('{n} reporting instances', { n: n(service.instances) }) : t('Not reporting now')}
        </StatusChip>
      </header>
      <p className="bp-desc" dir="auto">{known ? t(known) : service.description || t('No service description registered')}</p>
      <AccessControls service={service} canEdit={canEdit} onChange={onChange} />
      {offer && <p className="bp-offer"><StatusChip tone="info" icon={Tag}>{t('Draft price saved')}</StatusChip></p>}
      {offers && service.endpoints.length > 0 && <OfferEditor service={service.name} offer={offer} />}
      {service.endpoints.length > 0 && <details className="bp-more">
        <summary>{t('Registered endpoints')} <span className="bp-count">{n(service.endpoints.length)}</span></summary>
        <ul>{service.endpoints.map((endpoint) => <li key={endpoint}><code>{endpoint}</code></li>)}</ul>
      </details>}
    </article>
  )
}
