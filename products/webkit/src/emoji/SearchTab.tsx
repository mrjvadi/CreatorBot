// Search of Telegram's own emoji: a plain emoji finds look-alikes, words find
// sets, nothing shows the featured sets.

import { useEffect, useState, type FormEvent } from 'react'
import { ArrowRight, Search } from 'lucide-react'
import { ApiError } from '../api'
import { useT } from '../i18n'
import { n } from '../lib'
import { Empty, Skeleton } from '../ui/feedback'
import { emojiError } from './errors'
import type { Emoji, EmojiApi, EmojiSet, Found } from './api'
import { EmojiArt } from './EmojiArt'
import { Grid } from './Grid'

type State = { at: 'loading' } | { at: 'off' } | { at: 'error'; error: string } | { at: 'ok'; found: Found }

export function SearchTab({ api, onPick }: { api: EmojiApi; onPick: (e: Emoji) => void }) {
  const { t } = useT()
  const [typed, setTyped] = useState('')
  const [asked, setAsked] = useState({ q: '', again: 0 })
  const [state, setState] = useState<State>({ at: 'loading' })
  const [set, setSet] = useState<EmojiSet>()
  useEffect(() => {
    let live = true
    setState({ at: 'loading' })
    setSet(undefined)
    api.search(asked.q).then(
      (found) => live && setState({ at: 'ok', found }),
      (e) => live && setState(e instanceof ApiError && e.code === 'search_off' ? { at: 'off' } : { at: 'error', error: emojiError(e) }),
    )
    return () => {
      live = false
    }
  }, [api, asked])
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setAsked((a) => ({ q: typed.trim(), again: a.again + 1 }))
  }
  if (state.at === 'off') return <p className="hint">{t('Search is not enabled yet; saved emoji and set links work.')}</p>
  if (set) return <SetView api={api} set={set} onPick={onPick} onBack={() => setSet(undefined)} />
  return (
    <>
      <form className="em-search" role="search" onSubmit={submit}>
        <input dir="auto" type="search" maxLength={64} value={typed} aria-label={t('Search emoji')} placeholder={t('A word, or one emoji')} onChange={(e) => setTyped(e.target.value)} />
        <button type="submit" className="secondary" aria-label={t('Search')}><Search aria-hidden /></button>
      </form>
      {state.at === 'loading' && <Skeleton rows={4} />}
      {state.at === 'error' && (
        <p className="field-error" role="alert">
          {t(state.error)} <button type="button" className="ghost sm" onClick={() => setAsked((a) => ({ ...a, again: a.again + 1 }))}>{t('Retry')}</button>
        </p>
      )}
      {state.at === 'ok' && <Results found={state.found} onSet={setSet} onPick={onPick} />}
    </>
  )
}

function Results({ found, onSet, onPick }: { found: Found; onSet: (s: EmojiSet) => void; onPick: (e: Emoji) => void }) {
  const { t } = useT()
  if (!found.sets.length && !found.emoji.length) return <Empty title={t('Nothing found')}><p className="hint">{t('Try an English word or one emoji.')}</p></Empty>
  return (
    <>
      {found.emoji.length > 0 && <Grid items={found.emoji} label={t('Found emoji')} onPick={onPick} />}
      <ul className="em-sets">
        {found.sets.map((s) => (
          <li key={s.name}>
            <button type="button" className="ghost" onClick={() => onSet(s)}>
              {s.cover ? <EmojiArt emoji={{ id: s.cover }} /> : <span className="em-art" />}
              <bdi className="em-title">{s.title || s.name}</bdi>
              <span className="hint">{t('{count} emoji', { count: n(s.count) })}</span>
            </button>
          </li>
        ))}
      </ul>
    </>
  )
}

function SetView({ api, set, onPick, onBack }: { api: EmojiApi; set: EmojiSet; onPick: (e: Emoji) => void; onBack: () => void }) {
  const { t } = useT()
  const [emoji, setEmoji] = useState<Emoji[]>()
  const [note, setNote] = useState<{ key: string; count?: number }>()
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    api.set(set.name).then((r) => setEmoji(r.emoji), (e) => setNote({ key: emojiError(e) }))
  }, [api, set.name])
  const add = () => {
    setBusy(true)
    api.addSet(`https://t.me/addemoji/${set.name}`).then(
      (r) => setNote({ key: '{count} emoji added', count: r.added }),
      (e) => setNote({ key: emojiError(e) }),
    ).finally(() => setBusy(false))
  }
  return (
    <>
      <div className="em-tools">
        <button type="button" className="ghost sm" onClick={onBack}><ArrowRight aria-hidden className="em-back" /> {t('Back')}</button>
        <bdi className="em-title">{set.title || set.name}</bdi>
        <button type="button" className="secondary sm" disabled={busy || !emoji} onClick={add}>{t('Add the whole set')}</button>
      </div>
      {note && <p className="hint" role="status">{t(note.key, { count: n(note.count ?? 0) })}</p>}
      {!emoji && !note && <Skeleton rows={4} />}
      {emoji && <Grid items={emoji} label={set.title || set.name} onPick={onPick} />}
    </>
  )
}
