import type { ReactNode } from 'react'
import { useT } from '../../../i18n'
import { useRoute } from '../../../lib'
import { ErrorState, NavTabs, PageHeader } from '../../../ui'
import { ADS_DOWN } from '../shared'
import '../../../styles/pages/admin.css'
import '../../../styles/pages/admin-ads.css'

// One header and one tab bar for the five ads routes, shown even when the
// ads service is down (the tabs stay usable, only that part says so).

export function AdsLayout({ lead, action, error, onRetry, children }: { lead: string; action?: ReactNode; error?: string | null; onRetry?: () => void; children?: ReactNode }) {
  const { t } = useT()
  const route = useRoute()
  const tabs = [
    { to: '/admin/ads', label: t('Overview') },
    { to: '/admin/ads/campaigns', label: t('Sponsors') },
    { to: '/admin/ads/categories', label: t('Bot categories') },
    { to: '/admin/ads/publishers', label: t('Publishers') },
    { to: '/admin/ads/reports', label: t('Ad reports') },
    { to: '/admin/ads/verify', label: t('Verification') },
    { to: '/admin/ads/audit', label: t('Audit details') },
    { to: '/admin/ads/pricing', label: t('Pricing') },
    { to: '/admin/ads/settlements', label: t('Payouts') },
  ]
  return (
    <>
      <PageHeader title={t('Ads management')} lead={lead} action={action} />
      <NavTabs label={t('Ads sections')} items={tabs.map((x) => ({ ...x, active: route === x.to }))} />
      {error ? <ErrorState title={error === ADS_DOWN ? t('Ads management is not available') : undefined} error={error} onRetry={onRetry} /> : children}
    </>
  )
}
