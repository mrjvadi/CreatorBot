import type { AgentSettings, BotLanguage, Persona, Rudeness, Tone } from '../../../agentApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Card, CardHeader, Field, Select, Textarea, TextInput } from '../../../ui'
import { useFieldText } from './fieldText'
import { PRESETS } from './presets'
import { RUDENESS } from './rudeness'
import { CHARACTER_MAX, characters } from './rules'
import type { SettingsState } from './useSettings'

const TONES: [Tone, string][] = [['friendly', 'Friendly'], ['formal', 'Formal'], ['witty', 'Witty'], ['brief', 'Brief']]
const LANGUAGES: [BotLanguage, string][] = [['auto', 'Same as the question'], ['fa', 'Persian'], ['en', 'English']]

type Props = { settings: SettingsState; draft: AgentSettings }

export function PersonalityTab({ settings, draft }: Props) {
  const { t } = useT()
  const persona = draft.persona
  const change = (patch: Partial<Persona>) => settings.edit({ persona: { ...persona, ...patch } })
  return (
    <div className="agn-stack">
      <Card as="section">
        <CardHeader title={t('Ready characters')} lead={t('Choosing one fills in the character, tone and greeting. Nothing is saved until you press save.')} />
        <div className="agn-presets">
          {PRESETS.map((p) => (
            <button key={p.id} type="button" className="agn-preset" aria-pressed={persona.character === t(p.character)}
              onClick={() => change({ tone: p.tone, character: t(p.character), greeting: t(p.greeting) })}>
              <b>{t(p.title)}</b>
              <span>{t(p.character)}</span>
            </button>
          ))}
        </div>
      </Card>
      <div className="agn-cols">
        <CharacterForm persona={persona} change={change} settings={settings} />
        <Preview persona={persona} />
      </div>
      <Card as="section">
        <CardHeader title={t('Response and learning policies')} lead={t('Changes apply after saving. Safety checks stay active.')} />
        <Field label={t('Response rules')} hint={t('Custom rules bypass shared knowledge answers. Each field accepts up to 2000 characters.')}>
          <Textarea dir="auto" rows={4} maxLength={2000} value={persona.rules ?? ''} onChange={e => change({ rules: e.target.value })} />
        </Field>
        <Field label={t('Teaching instructions')} hint={t('Specify which examples and tone to use for reusable answers.')}>
          <Textarea dir="auto" rows={4} maxLength={2000} value={persona.learning_guide ?? ''} onChange={e => change({ learning_guide: e.target.value })} />
        </Field>
        <Field label={t('Independent reviewer')} hint={t('Enter review criteria to enable checks before new lessons are stored. Reviews use the daily learning budget. Leave blank to disable.')}>
          <Textarea dir="auto" rows={4} maxLength={2000} value={persona.review_guide ?? ''} onChange={e => change({ review_guide: e.target.value })} />
        </Field>
      </Card>
    </div>
  )
}

function CharacterForm({ persona, change, settings }: { persona: Persona; change: (p: Partial<Persona>) => void; settings: SettingsState }) {
  const { t } = useT()
  const error = useFieldText(settings.fields)
  const length = characters(persona.character)
  const tooLong = length > CHARACTER_MAX ? t('The character text can be up to {max} characters.', { max: n(CHARACTER_MAX) }) : null
  return (
    <Card as="section">
      <CardHeader title={t('Character')} />
      <Field label={t('Name')} error={error('name')}>
        <TextInput dir="auto" value={persona.name} onChange={(e) => change({ name: e.target.value })} />
      </Field>
      <Field label={t('Character text')} hint={t('The fixed safety rules always win over this text.')} error={tooLong ?? error('character')}>
        <Textarea dir="auto" rows={7} value={persona.character} onChange={(e) => change({ character: e.target.value })} />
      </Field>
      <p className={'agn-length' + (tooLong ? ' is-over' : '')}>{t('{n} of {max} characters', { n: n(length), max: n(CHARACTER_MAX) })}</p>
      <div className="agn-pair">
        <Field label={t('Tone')} error={error('tone')}>
          <Select value={persona.tone} onChange={(e) => change({ tone: e.target.value as Tone })}>
            {TONES.map(([id, label]) => <option key={id} value={id}>{t(label)}</option>)}
          </Select>
        </Field>
        <Field label={t('Answer language')} error={error('language')}>
          <Select value={persona.language} onChange={(e) => change({ language: e.target.value as BotLanguage })}>
            {LANGUAGES.map(([id, label]) => <option key={id} value={id}>{t(label)}</option>)}
          </Select>
        </Field>
      </div>
      {persona.rudeness && (
        <Field label={t('When someone is rude to it')} error={error('rudeness')}>
          <Select value={persona.rudeness} onChange={(e) => change({ rudeness: e.target.value as Rudeness })}>
            {RUDENESS.map(([id, label]) => <option key={id} value={id}>{t(label)}</option>)}
          </Select>
        </Field>
      )}
      <Field label={t('Greeting')} hint={t('Shown when a person sends /start.')} error={error('greeting')}>
        <Textarea dir="auto" rows={3} value={persona.greeting} onChange={(e) => change({ greeting: e.target.value })} />
      </Field>
    </Card>
  )
}

function Preview({ persona }: { persona: Persona }) {
  const { t } = useT()
  return (
    <Card as="section" className="agn-preview">
      <CardHeader title={t('Greeting preview')} />
      <div className="agn-chat">
        <div className="agn-bubble">
          <b dir="auto">{persona.name || '—'}</b>
          {persona.greeting.trim()
            ? <p className="agn-text" dir="auto">{persona.greeting}</p>
            : <p className="agn-sub">{t('No greeting written: the bot’s own greeting is used.')}</p>}
        </div>
        <span className="agn-command" dir="ltr">/start</span>
      </div>
    </Card>
  )
}
