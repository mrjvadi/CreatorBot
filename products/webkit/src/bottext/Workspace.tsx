// The editor column: the chosen message, its buttons, history and the save bar.

import { useState } from 'react'
import { ArrowRight } from 'lucide-react'
import { useT } from '../i18n'
import { Notice } from '../ui/feedback'
import type { Preview, Revision, TextsApi, View } from './api'
import { textOf, type Selection } from './edit'
import { HistoryList } from './HistoryList'
import { KeyboardCard } from './keyboard/KeyboardCard'
import { LAYOUT } from './keyboard/keys'
import { parseLayout } from './keyboard/layout'
import { labelOfItem } from './keyboard/model'
import { isBroken, RestoreConfirm, SaveBar, useSaving } from './saving'
import { TextEditor } from './TextEditor'
import type { useTexts } from './useTexts'

type Props = {
  api: TextsApi
  view: View
  texts: ReturnType<typeof useTexts>
  preview: Preview | undefined
  selected: Selection
  onSelect: (s: Selection) => void
  onList: () => void
}

export function Workspace({ api, view, texts, preview, selected, onSelect, onList }: Props) {
  const { t } = useT()
  const [history, setHistory] = useState('')
  const [asking, setAsking] = useState<Revision>()
  const textKey = textOf(view, selected)
  const text = view.texts.find((x) => x.key === textKey)
  const screens = view.screens.filter((x) => x.text === textKey)
  const open = selected.kind === 'button' ? selected.key : ''
  const label = (name: string) => text?.vars.find((v) => v.name === name)?.label ?? view.own_vars.find((v) => v.name === name)?.label ?? name
  // A saved arrangement as the names of its buttons, row by row.
  const describe = history.startsWith(LAYOUT)
    ? (value: string) => parseLayout(value).rows.map((r) => r.map((id) => labelOfItem(view, {}, id)).join(' | ')).join('\n')
    : undefined

  const saving = useSaving(api, view, texts, label)
  const { busy, error, write } = saving
  const reset = (key: string) => {
    if (text && text.value !== null) void write(() => api.reset(view.version, key), 'The default is back', (k) => k !== key)
    else texts.edit(key, { value: null, hidden: false })
  }
  const toggleHistory = (key: string) => setHistory((h) => (h === key ? '' : key))

  return (
    <div className="bt-work">
      <button type="button" className="ghost sm bt-back" onClick={onList}>
        <ArrowRight className="flip-ltr" aria-hidden /> {t('All messages')}
      </button>
      {text && (
        <>
          <TextEditor key={text.key} item={text} edit={texts.current(text.key)} shown={preview?.texts[text.key]} onEdit={(e) => texts.edit(text.key, e)} busy={busy} onReset={() => reset(text.key)} onHistory={() => toggleHistory(text.key)} />
          {screens.filter((s) => !s.no_keys).map((screen) => (
            <KeyboardCard
              key={screen.id}
              view={view}
              drafts={texts.drafts}
              preview={preview}
              screen={screen}
              open={selected.screen === undefined || selected.screen === screen.id ? open : ''}
              busy={busy}
              onOpen={(id) => onSelect(id ? { kind: 'button', key: id, screen: screen.id } : { kind: 'text', key: screen.text })}
              onEdit={texts.edit}
              onHistory={toggleHistory}
            />
          ))}
        </>
      )}
      {history !== '' && <HistoryList key={history} api={api} itemKey={history} version={view.version} disabled={busy || texts.dirty} onRestore={setAsking} label={label} describe={describe} />}
      {error && <Notice kind="error">{error}</Notice>}
      {texts.dirty && <SaveBar saving={saving} broken={isBroken(preview, texts.drafts)} />}
      <RestoreConfirm revision={asking} describe={describe} label={label} onClose={() => setAsking(undefined)} onConfirm={(rev) => saving.restore(history, rev)} />
    </div>
  )
}
