import { useState, type FormEvent } from 'react'
import { agentApi, type TryAnswer } from '../../../agentApi'
import { useT } from '../../../i18n'
import { describe } from '../../../lib'
import { Badge, Button, Card, CardHeader, Field, Notice, Textarea, useErrorText } from '../../../ui'
import { TOOL_NAMES, webAddress } from './rules'
import { useDuration } from './useDuration'

export function TryIt() {
  const { t } = useT()
  const words = useErrorText()
  const [message, setMessage] = useState('')
  const [busy, setBusy] = useState(false)
  const [answer, setAnswer] = useState<TryAnswer | null>(null)
  const [error, setError] = useState('')
  const ask = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    setAnswer(null)
    try {
      setAnswer(await agentApi.ask(message.trim()))
    } catch (x) {
      setError(describe(x))
    }
    setBusy(false)
  }
  return (
    <Card as="section">
      <CardHeader title={t('Try it')} lead={t('Ask as you would in Telegram. The saved settings are used and nothing is stored.')} />
      <form onSubmit={(e) => void ask(e)}>
        <Field label={t('Your question')}>
          <Textarea dir="auto" rows={3} maxLength={4000} placeholder={t('For example: what is in the news today?')} value={message} onChange={(e) => setMessage(e.target.value)} />
        </Field>
        <Button type="submit" loading={busy} disabled={!message.trim()}>{t('Ask')}</Button>
      </form>
      <div aria-live="polite">
        {busy && <p className="agn-sub">{t('Thinking… this can take up to 3 minutes.')}</p>}
        {error && <Notice tone="error">{words(error)}</Notice>}
        {answer && <Answer answer={answer} />}
      </div>
    </Card>
  )
}

function Answer({ answer }: { answer: TryAnswer }) {
  const { t } = useT()
  const duration = useDuration()
  return (
    <div className="agn-answer">
      <h3>{t('Answer')}</h3>
      <p className="agn-text" dir="auto">{answer.answer}</p>
      {answer.sources.length > 0 && (
        <>
          <h3>{t('Sources')}</h3>
          <ul className="agn-sources">
            {answer.sources.map((s, i) => {
              const url = webAddress(s.url)
              return (
                <li key={i}>
                  {url ? <a href={url} target="_blank" rel="noreferrer noopener" dir="auto">{s.title || url}</a> : <span dir="auto">{s.title}</span>}
                </li>
              )
            })}
          </ul>
        </>
      )}
      <h3>{t('Tools used')}</h3>
      <div className="chips">
        {answer.tools.length === 0 && <span className="agn-sub">{t('No tool was used')}</span>}
        {answer.tools.map((tool, i) => <Badge key={i}>{t(TOOL_NAMES[tool] ?? tool)}</Badge>)}
      </div>
      <p className="agn-sub">{t('Took {time}', { time: duration(answer.ms) })}</p>
    </div>
  )
}
