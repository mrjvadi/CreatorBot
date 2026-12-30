import { agentApi, type AgentSettings } from '../../../agentApi'
import { useT } from '../../../i18n'
import { Card, CardHeader, Field, Select, Switch } from '../../../ui'
import { useLive } from '../shared'
import { FEATURES, withoutEffect } from './features'
import { DownloadsCard } from './DownloadsCard'
import { useFieldText } from './fieldText'
import { NumberField } from './NumberField'
import type { SettingsState } from './useSettings'

type Props = { settings: SettingsState; draft: AgentSettings }

export function ToolsTab({ settings, draft }: Props) {
  const { t } = useT()
  return (
    <div className="agn-cols">
      <Card as="section">
        <CardHeader title={t('Tools')} />
        <div className="agn-switches">
          {FEATURES.filter(([key]) => key in draft.features).map(([key, label, hint]) => (
            <Switch key={key} label={t(label)} hint={t(withoutEffect(key, (k) => !!draft.features[k]) ?? hint)} checked={!!draft.features[key]} onChange={(on) => settings.edit({ features: { ...draft.features, [key]: on } })} />
          ))}
        </div>
      </Card>
      <div className="agn-stack">
        <Limits settings={settings} draft={draft} />
        {draft.downloads && <DownloadsCard settings={settings} downloads={draft.downloads} />}
      </div>
    </div>
  )
}

function Limits({ settings, draft }: Props) {
  const { t } = useT()
  const error = useFieldText(settings.fields)
  const models = useLive(agentApi.models, [])
  // The model in use stays choosable even when the list does not have it.
  const ids = [...new Set([draft.model, ...(models.data?.items ?? []).map((m) => m.id)])].filter(Boolean)
  const limits = draft.limits
  return (
    <Card as="section">
      <CardHeader title={t('Model and limits')} />
      <Field label={t('Model')} hint={models.error ? t('The model list is not available. The current model is kept.') : undefined} error={error('model')}>
        <Select dir="ltr" value={draft.model} disabled={models.loading} onChange={(e) => settings.edit({ model: e.target.value })}>
          {ids.map((id) => <option key={id} value={id}>{id}</option>)}
        </Select>
      </Field>
      <NumberField label={t('Most steps per question')} hint={t('How many times the model may be called for one question. Default 8.')} error={error('max_steps')}
        value={limits.max_steps} onChange={(max_steps) => settings.edit({ limits: { ...limits, max_steps } })} />
      <NumberField label={t('Keep history (days)')} hint={t('Older conversations are deleted. Default 30.')} error={error('history_days')}
        value={limits.history_days} onChange={(history_days) => settings.edit({ limits: { ...limits, history_days } })} />
    </Card>
  )
}
