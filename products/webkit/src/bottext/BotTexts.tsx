// The "texts and buttons" page of a bot: list, editor and a demo phone.

import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import { MessageSquareText, Smartphone } from 'lucide-react'
import type { Call } from '../api'
import { useT } from '../i18n'
import { Notice, Skeleton } from '../ui/feedback'
import { PageHead, Tabs } from '../ui/page'
import { EmojiCall } from './emojiContext'
import { createTextsApi, type Preset, type View, type TextsApi } from './api'
import { LanguageBar } from './LanguageBar'
import { textOf, type Selection } from './edit'
import { drafted } from './keyboard/model'
import { Phone } from './phone/Phone'
import { TextList } from './TextList'
import { usePreview, useTexts } from './useTexts'
import { Workspace } from './Workspace'
import './bottext.css'
import './keyboard/keyboard.css'
import '../emoji/emoji.css'

/** Tells the styles where the page starts: whatever a product puts above it, the
 *  phone demo takes the room that is left. */
function usePageTop() {
  const ref = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const measure = () => el.style.setProperty('--bt-top', `${Math.round(el.getBoundingClientRect().top + window.scrollY)}px`)
    const sized = new ResizeObserver(measure)
    sized.observe(document.body)
    measure()
    return () => sized.disconnect()
  }, [])
  return ref
}

export function BotTexts({ call }: { call: Call }) {
  const { t, lang: ui } = useT()
  // '' until the owner picks one: the server answers with the bot's language.
  const [lang, setLang] = useState('')
  const page = usePageTop()
  return (
    <div className="page-stack bt-page" ref={page}>
      <PageHead title={t('Texts and buttons')} sub={t('What your bot says, shown as your users see it.')} />
      <Edition key={lang} call={call} lang={lang} ui={ui} onLang={setLang} />
    </div>
  )
}

/** The page in one language; changing it starts afresh, drafts included. */
function Edition({ call, lang, ui, onLang }: { call: Call; lang: string; ui: string; onLang: (code: string) => void }) {
  const { t } = useT()
  const api = useMemo(() => createTextsApi(call, lang, ui), [call, lang, ui])
  const texts = useTexts(api)
  return (
    <>
      {texts.error && <Notice kind="error" retry={texts.reload}>{t(texts.error)}</Notice>}
      {!texts.view && !texts.error && <Skeleton rows={6} />}
      {texts.view && <LanguageBar view={texts.view} dirty={texts.dirty} onLang={onLang} />}
      {texts.view && (
        <EmojiCall.Provider value={texts.view.emoji ? call : null}>
          <Page api={api} view={texts.view} texts={texts} />
        </EmojiCall.Provider>
      )}
    </>
  )
}

function Page({ api, view, texts }: { api: TextsApi; view: View; texts: ReturnType<typeof useTexts> }) {
  const { t } = useT()
  const first = view.screens.find((s) => s.id === view.start)?.text ?? view.texts[0]?.key ?? ''
  const [selected, setSelected] = useState<Selection>({ kind: 'text', key: first })
  const [tab, setTab] = useState<'edit' | 'demo'>('edit')
  const [open, setOpen] = useState(false)
  const [editing, setEditing] = useState(false)
  const [preset, setPreset] = useState<Preset>('')
  const { preview, failed } = usePreview(api, view, texts.drafts, preset)

  const demo = useMemo(() => preview && drafted(view, preview, texts.drafts), [view, preview, texts.drafts])
  // The list and the demo know messages; a button stays with its message.
  const shown: Selection = selected.kind === 'button' ? selected : { kind: 'text', key: textOf(view, selected) }
  const choose = (s: Selection) => {
    setSelected(s)
    setOpen(true)
  }
  // On a phone, pressing something in the demo leads to its editor.
  const chooseFromDemo = (s: Selection) => {
    choose(s)
    setTab('edit')
  }

  return (
    <>
      <div className="bt-tabs">
        <Tabs label={t('Texts and buttons')} value={tab} onChange={setTab} tabs={[{ key: 'edit', label: t('Editor'), icon: MessageSquareText }, { key: 'demo', label: t('Demo'), icon: Smartphone }]} />
      </div>
      {failed && <Notice kind="error">{t(failed)}</Notice>}
      <div className="bt-grid" data-tab={tab} data-open={open}>
        <TextList view={view} drafts={texts.drafts} selected={{ kind: 'text', key: textOf(view, selected) }} onSelect={choose} />
        <Workspace api={api} view={view} texts={texts} preview={preview} selected={selected} onSelect={choose} onList={() => setOpen(false)} />
        {demo ? (
          <Phone view={demo.view} preview={demo.preview} selected={shown} editing={editing} onEditing={setEditing} onSelect={chooseFromDemo} preset={preset} onPreset={setPreset} />
        ) : (
          <div className="bt-demo"><Skeleton rows={8} /></div>
        )}
      </div>
    </>
  )
}
