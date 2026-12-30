import { useState, type FormEvent } from 'react'
import { Save, Search } from 'lucide-react'
import { botTokens, type BotToken, type TokenPreview } from '../../../botTokensApi'
import { useT } from '../../../i18n'
import { Button, Card, CardHeader, Field, Notice, SecretInput, TextInput, useToast } from '../../../ui'
import { consequences, handle, useProblem } from './words'

// Two steps: check the token, then save it, typing the @username when it is
// another bot.
export function Replace({ bot, ready, onDone }: { bot: BotToken; ready: boolean; onDone: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const problem = useProblem()
  const [token, setToken] = useState('')
  const [seen, setSeen] = useState<TokenPreview | null>(null)
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const confirmed = !!seen && (seen.same_bot || typed.trim().replace(/^@/, '').toLowerCase() === seen.username.toLowerCase())

  async function run(work: () => Promise<void>) {
    if (busy) return
    setBusy(true)
    setError(null)
    try {
      await work()
    } catch (e) {
      setError(problem(e))
    } finally {
      setBusy(false)
    }
  }

  function submit(e: FormEvent) {
    e.preventDefault()
    const value = token.trim()
    if (!value) return
    void run(async () => {
      if (!seen) return setSeen(await botTokens.check(bot.bot, value))
      if (!confirmed) return
      await botTokens.save(bot.bot, value, seen.same_bot ? '' : typed.trim(), bot.revision)
      toast('ok', t('Saved. The services switch within a few seconds.'))
      setToken('')
      setSeen(null)
      setTyped('')
      onDone()
    })
  }

  return (
    <Card>
      <CardHeader title={t('New token')} />
      <form className="btok-form" onSubmit={submit}>
        <Field label={t('Bot token')} hint={t('From BotFather. It is sent once, stored encrypted and never shown again.')} error={error}>
          <SecretInput
            value={token}
            disabled={!ready}
            onChange={(e) => {
              setToken(e.target.value)
              setSeen(null)
              setTyped('')
              setError(null)
            }}
          />
        </Field>
        {seen && (
          seen.same_bot ? (
            <Notice tone="ok" title={t('The same bot: {name}', { name: handle(seen.username) })}>{t('It switches at once and nothing changes for people.')}</Notice>
          ) : (
            <>
              <Notice tone="warn" title={t('This is another bot: {name}', { name: handle(seen.username) })}>
                <ul>{consequences(bot.bot).map((c) => <li key={c}>{t(c)}</li>)}</ul>
              </Notice>
              <Field label={t('Type {name} to confirm', { name: handle(seen.username) })}>
                <TextInput ltr value={typed} autoComplete="off" spellCheck={false} onChange={(e) => setTyped(e.target.value)} />
              </Field>
            </>
          )
        )}
        <div className="btok-actions">
          {seen
            ? <Button type="submit" icon={Save} loading={busy} disabled={!confirmed}>{t('Save token')}</Button>
            : <Button type="submit" icon={Search} loading={busy} disabled={!ready || !token.trim()}>{t('Check token')}</Button>}
        </div>
        <p className="btok-note">{t('If a token leaked, change it in the server settings too: those are used when this service cannot be reached.')}</p>
      </form>
    </Card>
  )
}
