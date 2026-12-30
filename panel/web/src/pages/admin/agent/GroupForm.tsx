import type { BotLanguage, Features, Rudeness, Tone } from '../../../agentApi'
import type { GroupSettings } from '../../../agentGroupsApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Card, CardHeader, Field, Select, Switch, Textarea } from '../../../ui'
import { FEATURES, GROUP_FEATURES, withoutEffect } from './features'
import { useFieldText } from './fieldText'
import { GROUP_CHARACTER_MAX, RULES_MAX } from './groupRules'
import { NumberField } from './NumberField'
import { RUDENESS } from './rudeness'
import { characters } from './rules'
import type { GroupState } from './useGroup'
import { Words } from './Words'

const TONES: [Tone | '', string][] = [['', 'Same as the platform'], ['friendly', 'Friendly'], ['formal', 'Formal'], ['witty', 'Witty'], ['brief', 'Brief']]
const LANGUAGES: [BotLanguage | '', string][] = [['', 'Same as the platform'], ['auto', 'Same as the question'], ['fa', 'Persian'], ['en', 'English']]

type Props = { state: GroupState; draft: GroupSettings }

export function GroupForm({ state, draft, global }: Props & { global: Features }) {
  return (
    <div className="agn-cols">
      <Voice state={state} draft={draft} />
      <div className="agn-stack">
        <Limits state={state} draft={draft} />
        <Tools state={state} draft={draft} global={global} />
      </div>
    </div>
  )
}

function LongText({ label, hint, error, value, max, onChange }: { label: string; hint: string; error: string | null; value: string; max: number; onChange: (v: string) => void }) {
  const { t } = useT()
  const length = characters(value)
  return (
    <>
      <Field label={label} hint={hint} error={error}>
        <Textarea dir="auto" rows={4} value={value} onChange={(e) => onChange(e.target.value)} />
      </Field>
      <p className={'agn-length' + (length > max ? ' is-over' : '')}>{t('{n} of {max} characters', { n: n(length), max: n(max) })}</p>
    </>
  )
}

function Voice({ state, draft }: Props) {
  const { t } = useT()
  const error = useFieldText(state.fields)
  return (
    <Card as="section">
      <CardHeader title={t('How it talks here')} />
      <div className="agn-pair">
        <Field label={t('Tone')} error={error('tone')}>
          <Select value={draft.tone} onChange={(e) => state.edit({ tone: e.target.value as Tone | '' })}>
            {TONES.map(([id, label]) => <option key={id} value={id}>{t(label)}</option>)}
          </Select>
        </Field>
        <Field label={t('Answer language')} error={error('language')}>
          <Select value={draft.language} onChange={(e) => state.edit({ language: e.target.value as BotLanguage | '' })}>
            {LANGUAGES.map(([id, label]) => <option key={id} value={id}>{t(label)}</option>)}
          </Select>
        </Field>
      </div>
      {draft.rudeness !== undefined && (
        <Field label={t('When someone is rude to it')} error={error('rudeness')}>
          <Select value={draft.rudeness} onChange={(e) => state.edit({ rudeness: e.target.value as Rudeness | '' })}>
            <option value="">{t('Same as the platform')}</option>
            {RUDENESS.map(([id, label]) => <option key={id} value={id}>{t(label)}</option>)}
          </Select>
        </Field>
      )}
      <Words label={t('Other names it answers to')} hint={t('Up to 5 single words, separated by commas.')} error={error('aliases')} value={draft.aliases} onChange={(aliases) => state.edit({ aliases })} />
      <Words label={t('Topics of the group')} hint={t('Up to 10, separated by commas.')} error={error('topics')} value={draft.topics} onChange={(topics) => state.edit({ topics })} />
      <LongText label={t('Character in this group')} hint={t('Empty means the platform’s character.')} error={error('character')} value={draft.character} max={GROUP_CHARACTER_MAX} onChange={(character) => state.edit({ character })} />
      <LongText label={t('Rules of the group')} hint={t('What it should and should not do here.')} error={error('rules')} value={draft.rules} max={RULES_MAX} onChange={(rules) => state.edit({ rules })} />
    </Card>
  )
}

function Limits({ state, draft }: Props) {
  const { t } = useT()
  const error = useFieldText(state.fields)
  return (
    <Card as="section">
      <CardHeader title={t('Limits and context')} />
      <div className="agn-pair">
        <NumberField label={t('Answers a day, whole group')} hint={t('0 means no limit.')} error={error('daily_limit')} value={draft.daily_limit} onChange={(daily_limit) => state.edit({ daily_limit })} />
        <NumberField label={t('Answers a day, each member')} hint={t('0 means no limit.')} error={error('person_daily_limit')} value={draft.person_daily_limit} onChange={(person_daily_limit) => state.edit({ person_daily_limit })} />
      </div>
      <div className="agn-switches">
        <Switch label={t('Use recent messages as context')} hint={t('The last 20 messages, kept in memory for 30 minutes.')} checked={draft.context} onChange={(context) => state.edit({ context })} />
        <Switch label={t('Adapt to the group')} hint={t('Once a day it learns the usual language, tone, length and topics.')} checked={draft.adapt} onChange={(adapt) => state.edit({ adapt })} />
      </div>
    </Card>
  )
}

function Tools({ state, draft, global }: Props & { global: Features }) {
  const { t } = useT()
  const error = useFieldText(state.fields)
  const turn = (key: string, on: boolean) => {
    // only a switched-off tool is stored; on is what the platform says
    const { [key]: _, ...rest } = draft.features
    state.edit({ features: on ? rest : { ...rest, [key]: false } })
  }
  const on = (key: string) => !!global[key] && draft.features[key] !== false
  return (
    <Card as="section">
      <CardHeader title={t('Tools in this group')} lead={t('Memory and reminders are never used in groups.')} />
      <div className="agn-switches">
        {FEATURES.filter(([key]) => GROUP_FEATURES.includes(key) && key in global).map(([key, label, hint]) => (
          <Switch key={key} label={t(label)} hint={t(global[key] ? (withoutEffect(key, on) ?? hint) : 'Off for everyone in “Tools and limits”.')}
            checked={on(key)} disabled={!global[key]} onChange={(next) => turn(key, next)} />
        ))}
      </div>
      {error('features') && <p className="agn-error" role="alert">{error('features')}</p>}
    </Card>
  )
}
