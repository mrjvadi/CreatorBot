import { Languages } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import type { Call } from '../api'
import { useT } from '../i18n'
import { describe, Link, useLoad } from '../lib'
import { Notice, Skeleton, Switch, useToast } from '../ui'

type BotLang = { code: string; name: string; dir: 'rtl' | 'ltr' }
type LangState = { lang: string; allowed: string[]; languages: BotLang[] }

// The language the bot speaks, and the ones people may pick while that is on
// (kit/lang's /api/lang).
export function BotLanguage({ call }: { call: Call }) {
  const { t, suggestLang } = useT()
  const toast = useToast()
  const api = useMemo(
    () => ({
      get: () => call<LangState>('GET', 'api/lang'),
      save: (body: { lang?: string; allowed?: string[] }) => call<LangState>('PUT', 'api/lang', body),
    }),
    [call],
  )
  const [state, reload, setState] = useLoad(() => api.get(), [api])
  const [busy, setBusy] = useState(false)
  const current = state.state === 'ok' ? state.data.lang : ''
  useEffect(() => {
    if (current) suggestLang(current)
  }, [current, suggestLang])
  if (state.state === 'loading') return <Skeleton rows={2} />
  if (state.state === 'error') return <Notice kind="error" retry={reload}>{t(state.error)}</Notice>
  const { lang, allowed, languages } = state.data
  async function save(body: { lang?: string; allowed?: string[] }) {
    setBusy(true)
    try {
      setState(await api.save(body))
      toast('ok', t('Saved'))
    } catch (e) {
      toast('error', t(describe(e)))
    } finally {
      setBusy(false)
    }
  }
  const pick = (code: string, on: boolean) => save({ allowed: languages.map((l) => l.code).filter((c) => (c === code ? on : allowed.includes(c))) })
  return (
    <section className="card">
      <div className="card-head">
        <div>
          <h2><Languages /> {t('Bot language')}</h2>
          <p className="lead">{t('Messages, buttons and menus are sent in this language.')}</p>
        </div>
      </div>
      <fieldset disabled={busy} style={{ border: 0, padding: 0, margin: 0 }}>
        <div className="rows">
          <label className="row-item">
            <span className="text">{t('Language')}</span>
            <select value={lang} onChange={(e) => save({ lang: e.target.value })}>
              {languages.map((l) => (
                <option key={l.code} value={l.code}>{l.name}</option>
              ))}
            </select>
          </label>
        </div>
        <p className="muted small" style={{ marginTop: 12 }}>
          {t('People pick from these only while their choice is switched on in')} <Link to="/features">{t('Features')}</Link>
        </p>
        <div className="rows">
          {languages.map((l) => (
            <Switch key={l.code} label={l.name} disabled={l.code === lang} checked={l.code === lang || allowed.includes(l.code)} onChange={(on) => pick(l.code, on)} />
          ))}
        </div>
      </fieldset>
    </section>
  )
}
