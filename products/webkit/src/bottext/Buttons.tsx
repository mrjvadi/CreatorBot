// The "buttons" page of a bot whose texts are not edited here: its screens and
// one keyboard at a time.

import { useMemo, useState } from 'react'
import { ArrowRight } from 'lucide-react'
import type { Call } from '../api'
import { useT } from '../i18n'
import { Notice, Skeleton } from '../ui/feedback'
import { PageHead } from '../ui/page'
import { createTextsApi, type Revision, type ScreenItem, type TextsApi, type View } from './api'
import { EmojiCall } from './emojiContext'
import { HistoryList } from './HistoryList'
import { KeyboardCard } from './keyboard/KeyboardCard'
import { ICON, LABEL, LAYOUT, OWN, STYLE, TEXT } from './keyboard/keys'
import { isOwn, parseLayout } from './keyboard/layout'
import { labelOfItem } from './keyboard/model'
import { isBroken, RestoreConfirm, SaveBar, useSaving } from './saving'
import { usePreview, useTexts } from './useTexts'
import './bottext.css'
import './keyboard/keyboard.css'
import '../emoji/emoji.css'

export function BotButtons({ call }: { call: Call }) {
  const { t, lang: ui } = useT()
  const api = useMemo(() => createTextsApi(call, '', ui), [call, ui])
  const texts = useTexts(api)
  return (
    <div className="page-stack bt-page">
      <PageHead title={t('Buttons')} sub={t('Move, rename, colour or take off the buttons, and add your own.')} />
      {texts.error && <Notice kind="error" retry={texts.reload}>{t(texts.error)}</Notice>}
      {!texts.view && !texts.error && <Skeleton rows={6} />}
      {texts.view && (
        <EmojiCall.Provider value={texts.view.emoji ? call : null}>
          <Screens api={api} view={texts.view} texts={texts} />
        </EmojiCall.Provider>
      )}
    </div>
  )
}

const titleOf = (view: View, screen: ScreenItem) => view.texts.find((x) => x.key === screen.text)?.title ?? screen.id
const keyboards = (view: View) => view.screens.filter((s) => !s.no_keys)

/** Every declared button of a screen, the removed ones included. */
const declaredIn = (screen: ScreenItem) => new Set(screen.default.rows.flat())

function changed(view: View, screen: ScreenItem): boolean {
  if (screen.custom) return true
  const keys = declaredIn(screen)
  return view.buttons.some((b) => keys.has(b.key) && (b.value !== null || b.hidden || b.color !== '' || !!b.icon))
}

/** Whether a draft belongs to the screen: its layout, a button or one of its own. */
function unsaved(screen: ScreenItem, drafts: string[]): boolean {
  const keys = declaredIn(screen)
  const own = screen.layout.rows.flat().filter(isOwn).map((id) => id.slice(1))
  return drafts.some((k) => k === LAYOUT + screen.id || keys.has(k) || keys.has(k.slice(STYLE.length)) || keys.has(k.slice(ICON.length)) || own.some((id) => k === OWN + id || k === LABEL + id || k === TEXT + id))
}

function Screens({ api, view, texts }: { api: TextsApi; view: View; texts: ReturnType<typeof useTexts> }) {
  const { t } = useT()
  const list = keyboards(view)
  const [id, setID] = useState(list[0]?.id ?? '')
  const [listed, setListed] = useState(true)
  const [open, setOpen] = useState('')
  const [history, setHistory] = useState('')
  const [asking, setAsking] = useState<Revision>()
  const screen = list.find((s) => s.id === id) ?? list[0]
  const { preview, failed } = usePreview(api, view, texts.drafts, '')
  const label = (name: string) => view.own_vars.find((v) => v.name === name)?.label ?? name
  const saving = useSaving(api, view, texts, label)
  // A saved arrangement as the names of its buttons, row by row.
  const describe = history.startsWith(LAYOUT)
    ? (value: string) => parseLayout(value).rows.map((r) => r.map((x) => labelOfItem(view, {}, x)).join(' | ')).join('\n')
    : undefined
  const choose = (next: string) => {
    setID(next)
    setOpen('')
    setHistory('')
    setListed(false)
  }
  const drafted = Object.keys(texts.drafts)

  if (!screen) return <Notice kind="info">{t('This bot has no buttons to arrange.')}</Notice>
  return (
    <>
      {failed && <Notice kind="error">{t(failed)}</Notice>}
      <div className="bt-grid bt-buttons" data-open={!listed}>
        <nav className="card pad-0 bt-list" aria-label={t('Screens')}>
          <h3>{t('Screens')}</h3>
          <ul>
            {list.map((s) => (
              <li key={s.id}>
                <button type="button" className="bt-item" aria-current={s.id === screen.id ? 'true' : undefined} onClick={() => choose(s.id)}>
                  <span>{titleOf(view, s)}</span>
                  {unsaved(s, drafted) ? <span className="pill warn">{t('Unsaved')}</span> : changed(view, s) ? <span className="pill accent">{t('Changed')}</span> : null}
                </button>
              </li>
            ))}
          </ul>
        </nav>
        <div className="bt-work">
          <button type="button" className="ghost sm bt-back" onClick={() => setListed(true)}>
            <ArrowRight className="flip-ltr" aria-hidden /> {t('All screens')}
          </button>
          <h2 className="bt-screen">{titleOf(view, screen)}</h2>
          <KeyboardCard
            key={screen.id}
            view={view}
            drafts={texts.drafts}
            preview={preview}
            screen={screen}
            open={open}
            busy={saving.busy}
            onOpen={setOpen}
            onEdit={texts.edit}
            onHistory={(key) => setHistory((h) => (h === key ? '' : key))}
          />
          {history !== '' && <HistoryList key={history} api={api} itemKey={history} version={view.version} disabled={saving.busy || texts.dirty} onRestore={setAsking} label={label} describe={describe} />}
          {saving.error && <Notice kind="error">{saving.error}</Notice>}
          {texts.dirty && <SaveBar saving={saving} broken={isBroken(preview, texts.drafts)} />}
          <RestoreConfirm revision={asking} describe={describe} label={label} onClose={() => setAsking(undefined)} onConfirm={(rev) => saving.restore(history, rev)} />
        </div>
      </div>
    </>
  )
}
