import { useState } from 'react'
import type { AgentSettings, GroupMode } from '../../../agentApi'
import { useT } from '../../../i18n'
import { Card, CardHeader, Field, Select, Textarea } from '../../../ui'
import { useFieldText } from './fieldText'
import { chatIDs } from './groupRules'
import { NumberField } from './NumberField'
import type { SettingsState } from './useSettings'

const MODES: [GroupMode, string][] = [['off', 'No group'], ['approved', 'Approved groups only'], ['all', 'Every group it is added to']]

// Which groups the agent answers in, and the ones approved ahead of joining.
export function GroupAccess({ settings, draft }: { settings: SettingsState; draft: AgentSettings }) {
  const { t } = useT()
  const error = useFieldText(settings.fields)
  const groups = draft.groups
  const [text, setText] = useState(() => groups.chat_ids.join('\n'))
  const typed = chatIDs(text)
  // after a discard or a reload the box shows the stored list again
  const stored = groups.chat_ids.join('\n')
  const value = typed && typed.join('\n') !== stored ? stored : text
  return (
    <Card as="section">
      <CardHeader title={t('Where it answers')} />
      <div className="agn-pair is-wide">
        <Field label={t('Groups')} hint={t('A blocked group gets no answer in any mode.')} error={error('mode')}>
          <Select value={groups.mode} onChange={(e) => settings.edit({ groups: { ...groups, mode: e.target.value as GroupMode, enabled: e.target.value !== 'off' } })}>
            {MODES.map(([id, label]) => <option key={id} value={id}>{t(label)}</option>)}
          </Select>
        </Field>
        <Field label={t('Groups approved in advance')} hint={t('One group id on each line, for example -1001234567890.')}
          error={typed ? error('chat_ids') : t('A group id is a negative number.')}>
          <Textarea dir="ltr" rows={2} value={value} onChange={(e) => {
            setText(e.target.value)
            const ids = chatIDs(e.target.value)
            if (ids) settings.edit({ groups: { ...groups, chat_ids: ids } })
          }} />
        </Field>
        {groups.daily_limit !== undefined && (
          <NumberField label={t('Answers a day, all groups together')} hint={t('0 means no limit.')} error={error('groups_daily_limit')}
            value={groups.daily_limit} onChange={(daily_limit) => settings.edit({ groups: { ...groups, daily_limit } })} />
        )}
      </div>
    </Card>
  )
}
