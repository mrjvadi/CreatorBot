import type { AgentSettings } from '../../../agentApi'
import type { LearnedNumbers } from '../../../agentLearnedApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Card, CardHeader, Switch } from '../../../ui'
import { useFieldText } from './fieldText'
import { NumberField } from './NumberField'
import type { SettingsState } from './useSettings'

// An answer from memory is one call to the AI service saved.
export function LearnedCounts({ today, month }: { today: LearnedNumbers; month: LearnedNumbers }) {
  const { t } = useT()
  const rows: [string, keyof LearnedNumbers][] = [
    ['Answered from memory (calls saved)', 'answered_from_memory'],
    ['Calls to the AI service', 'model_calls'],
    ['Of those, for learning', 'learning_calls'],
    ['Attempts to pry out secrets, turned away', 'probes'],
  ]
  return (
    <Card as="section">
      <table className="agn-counts">
        <thead>
          <tr><th scope="col"><span className="sr">{t('Measure')}</span></th><th scope="col">{t('Today')}</th><th scope="col">{t('30 days')}</th></tr>
        </thead>
        <tbody>
          {rows.map(([label, key]) => (
            <tr key={key}><th scope="row">{t(label)}</th><td>{n(today[key])}</td><td>{n(month[key])}</td></tr>
          ))}
        </tbody>
      </table>
    </Card>
  )
}

export function LearnedKeeping({ settings, draft }: { settings: SettingsState; draft: AgentSettings }) {
  const { t } = useT()
  const error = useFieldText(settings.fields)
  const on = draft.features.learned_answers
  const calls = draft.limits.daily_learning
  if (on === undefined && calls === undefined) return null
  return (
    <Card as="section">
      <CardHeader title={t('Learning')} />
      <div className="agn-pair is-wide">
        {on !== undefined && (
          <div className="agn-switches">
            <Switch label={t('Answer from memory')} hint={t('What the model was asked once is answered without asking again.')} checked={on}
              onChange={(learned_answers) => settings.edit({ features: { ...draft.features, learned_answers } })} />
          </div>
        )}
        {calls !== undefined && (
          <NumberField label={t('Most calls a day for learning')} hint={t('From 0 to 5000; 0 stops learning.')} error={error('daily_learning')} value={calls}
            onChange={(daily_learning) => settings.edit({ limits: { ...draft.limits, daily_learning } })} />
        )}
      </div>
    </Card>
  )
}
