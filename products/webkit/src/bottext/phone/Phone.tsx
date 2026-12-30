import { useEffect, useRef, useState } from 'react'
import { ChevronLeft, Menu, Moon, RotateCcw, Sun } from 'lucide-react'
import { useT } from '../../i18n'
import type { Preset, Preview, ScreenKey, View } from '../api'
import { press, say, screenForText, screenOf, type Chat } from '../chat'
import type { Selection } from '../edit'
import { Bubble, Keys, labelOf } from './Bubble'
import { useDemo } from './useDemo'

type Props = {
  view: View
  preview: Preview
  selected: Selection
  editing: boolean
  onEditing: (v: boolean) => void
  onSelect: (s: Selection) => void
  preset: Preset
  onPreset: (p: Preset) => void
}

const PRESETS: { value: Preset; label: string }[] = [
  { value: '', label: 'Ordinary user' },
  { value: 'long_name', label: 'Long name' },
  { value: 'symbols', label: 'Name with symbols' },
  { value: 'no_username', label: 'No username' },
  { value: 'zero_balance', label: 'Zero balance' },
]

/** The screen showing a text, unless the chat already ends on it. */
function reveal(view: View, chat: Chat, key: string): Chat | null {
  const screen = screenForText(view, key)
  const last = chat.messages[chat.messages.length - 1]
  if (!screen || (last?.from === 'bot' && last.screen === screen.id)) return null
  return { ...chat, messages: [...chat.messages, { id: chat.next, from: 'bot', screen: screen.id, trail: [] }], keyboard: screen.reply ? screen.id : chat.keyboard, next: chat.next + 1 }
}

export function Phone({ view, preview, selected, editing, onEditing, onSelect, preset, onPreset }: Props) {
  const { t } = useT()
  const demo = useDemo(view)
  const language = view.languages?.find((l) => l.code === view.lang)
  const [dark, setDark] = useState(() => document.documentElement.dataset.theme === 'dark')
  const scroll = useRef<HTMLDivElement>(null)
  const { chat } = demo
  // A text picked in the list is brought onto the phone; one picked on the phone is there already.
  const onPhone = useRef(false)
  useEffect(() => {
    if (!onPhone.current && selected.kind === 'text') demo.open((c) => reveal(view, c, selected.key) ?? c)
    onPhone.current = false
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selected.kind, selected.key])
  // The newest message stays in sight, also when the chat only now gets a size
  // (the demo tab is opened) or changes it (the screen turns, keys appear).
  useEffect(() => {
    const box = scroll.current
    if (!box) return
    const down = () => box.scrollTo({ top: box.scrollHeight })
    const sized = new ResizeObserver(down)
    sized.observe(box)
    down()
    return () => sized.disconnect()
  }, [chat.messages, demo.typing, preview])

  const pick = (s: Selection) => {
    onPhone.current = s.key !== selected.key
    onSelect(s)
  }
  const unsupported = () => demo.say(t('In the real bot this button runs an action; the demo has no screen for it.'))
  const botName = view.texts[0]?.vars.find((v) => v.name === 'bot_name')?.sample ?? t('Your bot')
  const orphan = selected.kind === 'text' && !screenForText(view, selected.key) ? selected.key : ''
  const keyboard = chat.keyboard ? screenOf(view, chat.keyboard) : undefined

  function pressReply(k: ScreenKey) {
    if (editing && k.label === undefined) return pick({ kind: 'button', key: k.key, screen: chat.keyboard ?? undefined })
    if (!k.to) return unsupported()
    demo.move((c) => say(view, c, labelOf(preview, k) ?? '', k.to))
  }

  return (
    <div className="bt-demo">
      <div className="bt-demo-bar">
        <div className="seg" role="group" aria-label={t('Demo mode')}>
          <button type="button" aria-pressed={!editing} onClick={() => onEditing(false)}>{t('Try it')}</button>
          <button type="button" aria-pressed={editing} onClick={() => onEditing(true)}>{t('Press to edit')}</button>
        </div>
        <label className="bt-try">
          <span className="sr-only">{t('Try with')}</span>
          <select value={preset} onChange={(e) => onPreset(PRESETS.find((p) => p.value === e.target.value)?.value ?? '')}>
            {PRESETS.map((p) => (
              <option key={p.value} value={p.value}>{t(p.label)}</option>
            ))}
          </select>
        </label>
      </div>

      <div className="bt-phone" data-theme={dark ? 'dark' : 'light'} dir={language?.dir} lang={language?.code}>
        <header>
          <button type="button" aria-label={t('Back')} disabled={chat.past.length === 0} onClick={demo.back}><ChevronLeft aria-hidden /></button>
          <span className="bt-avatar" aria-hidden>{botName.slice(0, 1)}</span>
          <span className="bt-title">
            <strong dir="auto">{botName}</strong>
            <small dir="auto">{demo.typing ? t('typing…') : t('bot')}</small>
          </span>
          <button type="button" aria-label={t('Start again')} title={t('Start again')} onClick={demo.restart}><RotateCcw aria-hidden /></button>
          <button type="button" aria-label={dark ? t('Light mode') : t('Dark mode')} onClick={() => setDark((d) => !d)}>{dark ? <Sun aria-hidden /> : <Moon aria-hidden />}</button>
        </header>
        <p className="bt-banner" dir="auto">{t('This is a demo: nothing is sent to Telegram and no money moves.')}</p>
        <div className="bt-chat" ref={scroll} role="log" aria-label={t('Demo chat')}>
          {chat.messages.map((m) =>
            m.from === 'user' ? (
              <div key={m.id} className="bt-msg bt-user"><div className="bt-bubble" dir="auto">{m.text}</div></div>
            ) : (
              <Bubble key={m.id} view={view} preview={preview} screen={screenOf(view, m.screen)} textKey={screenOf(view, m.screen)?.text ?? ''} editing={editing} selected={selected} onSelect={pick} onLink={(url) => demo.say(url)} onPress={(k) => (k.to ? demo.move((c) => press(view, c, m.id, k)) : unsupported())} />
            ),
          )}
          {orphan && <Bubble view={view} preview={preview} screen={undefined} textKey={orphan} editing={editing} selected={selected} onSelect={pick} onLink={(url) => demo.say(url)} onPress={unsupported} />}
          {demo.typing && <div className="bt-typing" aria-hidden><i /><i /><i /></div>}
        </div>
        {demo.notice && <p className="bt-notice" role="status" dir="auto">{demo.notice}</p>}
        <div className="bt-input">
          <button type="button" className="bt-start" onClick={demo.restart}><Menu aria-hidden /> <bdi>/start</bdi></button>
          <span dir="auto">{t('Message')}</span>
        </div>
        {keyboard && (
          <div className="bt-reply">
            <Keys preview={preview} rows={keyboard.rows} picked={(k) => editing && selected.kind === 'button' && selected.key === k} onKey={pressReply} />
          </div>
        )}
      </div>
    </div>
  )
}
