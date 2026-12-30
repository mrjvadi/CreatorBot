import { aiApi } from '../../../aiApi'
import { useT } from '../../../i18n'
import { ErrorState, PageHeader, Skeleton } from '../../../ui'
import { NotRunning } from '../../ai/NotRunning'
import { useAILoad } from '../../ai/useAILoad'
import { ModelsCard } from './Models'
import { SettingsCard } from './Settings'
import { UsageCard } from './Usage'
import '../../../styles/pages/ai.css'

export function AdminAIPage() {
  const { t } = useT()
  const [settings, reload, set] = useAILoad(aiApi.settings, [])
  return (
    <>
      <PageHeader title={t('Artificial intelligence')} lead={t('Prices, the TON rate and use of the AI service.')} />
      {settings.state === 'loading' && <Skeleton.Page />}
      {settings.state === 'off' && <NotRunning onRetry={reload} />}
      {settings.state === 'error' && <ErrorState error={settings.error} onRetry={reload} />}
      {settings.state === 'ok' && (
        <div className="ai-page">
          <SettingsCard view={settings.data} onSaved={set} />
          <ModelsCard />
          <UsageCard />
        </div>
      )}
    </>
  )
}
