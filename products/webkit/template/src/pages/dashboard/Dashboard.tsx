import { useT } from '@kit/i18n'
import { PageHead } from '@kit/ui'
import { useMe } from '../../App'

export function DashboardPage() {
  const { t } = useT()
  const me = useMe()
  return (
    <div className="page-stack">
      <PageHead title={t('Dashboard')} sub={'@' + me.bot_username} />
    </div>
  )
}
