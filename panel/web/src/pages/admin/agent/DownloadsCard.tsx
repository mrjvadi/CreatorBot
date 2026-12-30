import type { Downloads } from '../../../agentApi'
import { useT } from '../../../i18n'
import { Card, CardHeader, Switch } from '../../../ui'
import { useFieldText } from './fieldText'
import { NumberField } from './NumberField'
import type { SettingsState } from './useSettings'

export function DownloadsCard({ settings, downloads }: { settings: SettingsState; downloads: Downloads }) {
  const { t } = useT()
  const error = useFieldText(settings.fields)
  const change = (patch: Partial<Downloads>) => settings.edit({ downloads: { ...downloads, ...patch } })
  return (
    <Card as="section">
      <CardHeader title={t('Files and links')} lead={t('Platform admins have no limit. People on the list may use up to the largest size.')} />
      <div className="agn-pair is-wide">
        <NumberField label={t('Largest file (MB)')} hint={t('From 1 to 500.')} error={error('max_mb')} value={downloads.max_mb} onChange={(max_mb) => change({ max_mb })} />
        <NumberField label={t('Largest file for others (MB)')} hint={t('For people who are not on the list.')} error={error('guest_max_mb')} value={downloads.guest_max_mb} onChange={(guest_max_mb) => change({ guest_max_mb })} />
        <NumberField label={t('Files a day, each person')} hint={t('0 means no limit.')} error={error('downloads_daily_limit')} value={downloads.daily_limit} onChange={(daily_limit) => change({ daily_limit })} />
        <NumberField label={t('Links last (days)')} hint={t('From 1 to 365.')} error={error('link_days')} value={downloads.link_days} onChange={(link_days) => change({ link_days })} />
      </div>
      <div className="agn-switches">
        <Switch label={t('Others may download files')} checked={downloads.guest_downloads} onChange={(guest_downloads) => change({ guest_downloads })} />
        <Switch label={t('Others may make public links')} checked={downloads.guest_links} onChange={(guest_links) => change({ guest_links })} />
      </div>
    </Card>
  )
}
