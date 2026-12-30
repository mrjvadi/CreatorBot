import { useState } from 'react'
import { ExternalLink, RefreshCw } from 'lucide-react'
import { can } from '../../access'
import { adminBaseProg } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { useMe } from '../../App'
import '../../styles/pages/admin-baseprog.css'
import { Button, ErrorState, PageHeader, Skeleton, Tabs } from '../../ui'
import { KeysManager } from './BaseProgKeys'
import { Services } from './baseprog/Services'
import { useLive } from './shared'

export function BaseProgPage() {
  const { t } = useT()
  const me = useMe()
  const catalog = useLive(adminBaseProg.services, [])
  const [tab, setTab] = useState<'services' | 'keys'>('services')
  const data = catalog.data
  return <>
    <PageHeader title={t('baseProg services')} lead={data?.state === 'available' ? t('{n} services have reported', { n: n(new Set(data.items.map((x) => x.name)).size) }) : undefined}
      action={<div className="bp-actions">
        {data?.admin_url && <a className="btn btn-secondary" href={data.admin_url} target="_blank" rel="noopener noreferrer">
          <ExternalLink size={16} aria-hidden />{t('Open baseProg admin')}
        </a>}
        <Button variant="secondary" icon={RefreshCw} loading={catalog.loading || catalog.refreshing} onClick={catalog.reload}>{t('Refresh')}</Button>
      </div>} />
    <Tabs label={t('baseProg sections')} value={tab} onChange={(id) => setTab(id as 'services' | 'keys')}
      items={[{ id: 'services', label: t('Services') }, { id: 'keys', label: t('Keys') }]} />
    {tab === 'keys' && <KeysManager serviceNames={data ? data.items.map((x) => x.name) : []} found={data ? Object.fromEntries(data.items.map((x) => [x.name, x.endpoints])) : {}} />}
    {tab === 'services' && (catalog.loading ? <Skeleton.List rows={4} />
      : !data ? <ErrorState error={catalog.error} onRetry={catalog.reload} />
      : <Services catalog={data} canEdit={can(me, 'owner')} onChange={catalog.reload} />)}
  </>
}
