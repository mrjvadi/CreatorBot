import { Boxes, ExternalLink, RefreshCw } from 'lucide-react'
import { adminBaseProg } from '../../api'
import { useT } from '../../i18n'
import { n, useLoad } from '../../lib'
import { Button, EmptyState, ErrorState, Notice, PageHeader, Skeleton } from '../../ui'

export function BaseProgPage() {
  const { t } = useT()
  const [catalog, reload] = useLoad(adminBaseProg.services, [])
  return <>
    <PageHeader title={t('baseProg services')} action={<Button variant="secondary" icon={RefreshCw} loading={catalog.state === 'loading'} onClick={reload}>{t('Refresh')}</Button>} />
    {catalog.state === 'loading' && <Skeleton.List rows={4} />}
    {catalog.state === 'error' && <ErrorState error={catalog.error} onRetry={reload} />}
    {catalog.state === 'ok' && <>
      {catalog.data.admin_url && <a className="btn btn-secondary" href={catalog.data.admin_url} target="_blank" rel="noopener noreferrer">
        <ExternalLink size={16} aria-hidden />{t('Open baseProg admin')}
      </a>}
      {catalog.data.state === 'unavailable' && <Notice tone="warn">{t('baseProg discovery is unavailable')}</Notice>}
      {catalog.data.state === 'available' && (catalog.data.items.length ? (
        <div className="stack-sm">
          {catalog.data.items.map((service) => <section key={service.name + ':' + service.version} className="card">
            <h2><bdi>{service.name}</bdi></h2>
            <p className="muted small"><bdi>{service.version}</bdi> · {t('{n} reporting instances', { n: n(service.instances) })}</p>
            {service.endpoints.length > 0 && <details>
              <summary>{t('Registered endpoints')}</summary>
              <ul>{service.endpoints.map((endpoint) => <li key={endpoint}><code>{endpoint}</code></li>)}</ul>
            </details>}
          </section>)}
        </div>
      ) : <EmptyState icon={Boxes} title={t('No baseProg service has reported')} />)}
    </>}
  </>
}
