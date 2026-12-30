import { Megaphone } from 'lucide-react'
import { useT } from '../i18n'
import { n } from '../lib'
import { Empty } from '../ui'
import type { ActiveAd } from './api'

/** The ad buttons that are on right now, best first. */
export function ActiveAds({ ads }: { ads: ActiveAd[] }) {
  const { t } = useT()
  if (ads.length === 0) {
    return (
      <Empty title={t('No ad button is on right now')} icon={Megaphone}>
        <p className="muted small">{t('An ad shows only inside its days and hours, and only while the plan from the ad bot is valid.')}</p>
      </Empty>
    )
  }
  return (
    <ul className="items">
      {ads.map((a) => (
        <li key={a.id}>
          <span className="grow">{a.title}</span>
          <span className={'pill' + (a.mandatory ? ' warn' : '')}>{a.mandatory ? t('Required') : t('Optional')}</span>
          <span className="muted small">{t('Priority {n}', { n: n(a.priority) })}</span>
        </li>
      ))}
    </ul>
  )
}
