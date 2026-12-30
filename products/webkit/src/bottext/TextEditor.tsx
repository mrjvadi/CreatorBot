import { useId, useRef, useState } from 'react'
import { AlertTriangle, History, Lock, RotateCcw } from 'lucide-react'
import { EmojiPicker } from '../emoji/EmojiPicker'
import type { Emoji } from '../emoji/api'
import { useT } from '../i18n'
import { n } from '../lib/format'
import { Notice } from '../ui/feedback'
import type { Edit, TextItem, TextPreview } from './api'
import { insert, problemText, wrap, type Span } from './edit'
import { useEmojiCall } from './emojiContext'
import { parse, type Tree } from './rich/source'
import { SourceField } from './SourceField'
import { Toolbar } from './Toolbar'
import { VisualField, type VisualHandle } from './VisualField'

/** A source as words, with the names of its values. */
export function plainText(source: string, label: (name: string) => string): string {
  const words = (tree: Tree): string =>
    tree.map((x) => (x.t === 'text' ? x.text : x.t === 'el' ? words(x.children) : x.t === 'emoji' ? x.alt : `«${x.t === 'var' ? label(x.name) : x.name}»`)).join('')
  return words(parse(source) ?? [])
}

type Props = {
  item: TextItem
  edit: Edit
  shown?: TextPreview
  busy: boolean
  onEdit: (e: Edit) => void
  onReset?: () => void
  onHistory?: () => void
  /** Inside another editor: no card, no default, no history. */
  embedded?: boolean
  /** Where the text will be posted: what the emoji picker says about premium emoji. */
  emojiPlace?: 'bot' | 'channel'
}

export function TextEditor({ item, edit, shown, busy, onEdit, onReset, onHistory, embedded, emojiPlace }: Props) {
  const { t } = useT()
  const field = useRef<HTMLTextAreaElement>(null)
  const errorId = useId()
  const value = edit.value ?? item.default
  const label = (name: string) => item.vars.find((v) => v.name === name)?.label ?? name

  const visual = useRef<VisualHandle>(null)
  const [code, setCode] = useState(false)
  const [active, setActive] = useState<string[]>([])
  const emojiCall = useEmojiCall()
  const [picking, setPicking] = useState(false)
  // A text typed in the code view may not be drawable until its tags close.
  const source = code || parse(value) === null
  const chips = (kind: 'var' | 'key', name: string) => {
    const known = kind === 'key' || item.vars.some((v) => v.name === name)
    return { label: kind === 'key' ? name : label(name), required: kind === 'var' && item.required.includes(name), unknown: !known }
  }

  function typeInCode(change: (s: Span) => Span) {
    const el = field.current
    if (!el) return
    const next = change({ text: el.value, start: el.selectionStart, end: el.selectionEnd })
    onEdit({ value: next.text, hidden: false })
    requestAnimationFrame(() => {
      el.focus()
      el.setSelectionRange(next.start, next.end)
    })
  }
  function toggle(tag: string, href?: string) {
    if (!source) return visual.current?.toggle(tag, href)
    const name = tag === 'spoiler' ? 'tg-spoiler' : tag
    typeInCode((s) => wrap(s, href ? `<a href="${href.replaceAll('&', '&amp;')}">` : `<${name}>`, `</${name}>`))
  }
  const addValue = (name: string) => (source ? typeInCode((s) => insert(s, `{${name}}`)) : visual.current?.insertValue('var', name))
  const addEmoji = (e: Emoji) =>
    source ? typeInCode((s) => insert(s, `<tg-emoji emoji-id="${e.id}">${e.alt}</tg-emoji>`)) : visual.current?.insertEmoji(e.id, e.alt)
  const common = { value, label: item.title, invalid: !!shown?.problem, describedBy: shown?.problem ? errorId : undefined }
  const write = (v: string) => onEdit({ value: v, hidden: false })
  // A button's name is only a word in the text; the buttons themselves are in
  // their own card, so these are kept out of the way.
  const names = item.vars.filter((v) => v.name.startsWith('btn_'))
  const valueChip = (v: TextItem['vars'][number]) => (
    <button key={v.name} type="button" className="chip" title={`{${v.name}} · ${t('for example')} ${v.sample}`} onMouseDown={(e) => e.preventDefault()} onClick={() => addValue(v.name)}>
      {item.required.includes(v.name) && <Lock className="bt-lock" role="img" aria-label={t('Required')} />}
      {v.label}
    </button>
  )

  return (
    <section className={embedded ? 'bt-editor' : 'card bt-editor'} aria-labelledby={errorId + '-h'}>
      {embedded ? (
        <span className="field-label" id={errorId + '-h'}>{item.title}</span>
      ) : (
        <header className="card-head">
          <div>
            <h2 id={errorId + '-h'} dir="auto">{item.title}</h2>
            <p className="lead" dir="auto">{item.when}</p>
          </div>
          {edit.value === null ? <span className="pill">{t('The default wording')}</span> : <span className="pill accent">{t('Your text')}</span>}
        </header>
      )}

      {item.failure && edit.value !== null && (
        <Notice kind="warn">{t('Your text could not be sent, so the bot sent the default instead. Fix it and save again.')}</Notice>
      )}

      <div className="bt-bar">
        <Toolbar active={source ? [] : active} onToggle={toggle} onEmoji={emojiCall ? () => setPicking(true) : undefined} />
        <button type="button" className="chip bt-code" aria-pressed={source} disabled={source && !code} title={t('Show the source of the text')} onClick={() => setCode((c) => !c)}>
          {t('Code')}
        </button>
      </div>
      {emojiCall && <EmojiPicker call={emojiCall} place={emojiPlace} open={picking} onPick={addEmoji} onClose={() => setPicking(false)} />}
      {source ? (
        <SourceField field={field} {...common} onChange={write} />
      ) : (
        <VisualField handle={visual} {...common} chips={chips} known={(name) => item.vars.some((v) => v.name === name)} onChange={write} onActive={setActive} />
      )}
      {shown?.problem && (
        <p className="field-error" id={errorId} role="alert">
          <AlertTriangle aria-hidden /> {problemText(shown.problem, t, label)}
        </p>
      )}
      {shown && !shown.problem && (
        <p className={'hint' + (shown.longest > item.max ? ' bt-over' : '')}>
          {t('{used} of {max} characters with the longest values', { used: n(shown.longest), max: n(item.max) })}
        </p>
      )}

      {item.vars.length > 0 && (
        <>
          <h3 className="bt-sub">{t('Values you can use')}</h3>
          <div className="bt-vars">{item.vars.filter((v) => !names.includes(v)).map(valueChip)}</div>
        </>
      )}
      {names.length > 0 && (
        <details className="bt-default">
          <summary>{t('Mention a button’s name in the text')}</summary>
          <p className="hint">{t('This writes the name only. Buttons are added and arranged under the text.')}</p>
          <div className="bt-vars">{names.map(valueChip)}</div>
        </details>
      )}

      {!embedded && <div className="btn-row bt-actions">
        <button type="button" className="ghost sm" disabled={busy || edit.value === null} onClick={onReset}>
          <RotateCcw aria-hidden /> {t('Use the default')}
        </button>
        <button type="button" className="ghost sm" onClick={onHistory}>
          <History aria-hidden /> {t('History')}
        </button>
      </div>}
      {!embedded && edit.value !== null && (
        <details className="bt-default">
          <summary>{t('See the default text')}</summary>
          <pre dir="auto">{plainText(item.default, label)}</pre>
        </details>
      )}
    </section>
  )
}
