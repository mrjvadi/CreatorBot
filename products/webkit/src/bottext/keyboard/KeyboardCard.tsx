// The buttons of a message, under its text: the keyboard itself, the removed
// ones and the editor of the pressed one.

import { useState } from 'react'
import { History, Plus, RotateCcw } from 'lucide-react'
import { useT } from '../../i18n'
import { Confirm } from '../../ui/dialog'
import type { Edit, Preview, ScreenItem, View } from '../api'
import type { Drafts } from '../edit'
import { AddButton, type NewButton } from './AddButton'
import { ButtonPanel } from './ButtonPanel'
import { Grid, KEYBOARD_RTL } from './Grid'
import { defString, LABEL, LAYOUT, OWN, TEXT } from './keys'
import { append, DATA, isOwn, layoutString, move, take, type Layout } from './layout'
import { buttonOf, declaredKey, labelOfItem, layoutOf, ownOf } from './model'
import { useDrag } from './useDrag'

type Props = {
  view: View
  drafts: Drafts
  preview: Preview | undefined
  screen: ScreenItem
  open: string
  busy: boolean
  onOpen: (id: string) => void
  onEdit: (key: string, e: Edit) => void
  onHistory: (key: string) => void
}

const newID = () => Array.from(crypto.getRandomValues(new Uint8Array(8)), (n) => (n % 36).toString(36)).join('')

export function KeyboardCard({ view, drafts, preview, screen, open, busy, onOpen, onEdit, onHistory }: Props) {
  const { t } = useT()
  const [adding, setAdding] = useState(false)
  const [asking, setAsking] = useState<{ id: string } | 'reset'>()
  const layout = layoutOf(drafts, screen)
  const max = screen.reply ? view.limits.row_reply : view.limits.row_inline
  const setLayout = (l: Layout) => onEdit(LAYOUT + screen.id, { value: layoutString(l), hidden: false })
  const isBack = (id: string) => !isOwn(id) && (buttonOf(view, id)?.why === 'back' || declaredKey(view, id)?.to === '@back')
  const name = (id: string) => labelOfItem(view, drafts, id)
  // Bringing back a button hidden before there were keyboards shows it again.
  const unhide = (id: string) => buttonOf(view, id)?.hidden && onEdit(id, { value: drafts[id]?.value ?? buttonOf(view, id)!.value, hidden: false })

  const drag = useDrag(KEYBOARD_RTL, (id, drop) => {
    if (drop === 'shelf') {
      if (id !== DATA && !buttonOf(view, id)?.fixed) setAsking({ id })
      return
    }
    setLayout(move(layout, id, drop, max))
    if (!isOwn(id)) unhide(id)
  })

  const broken = new Set(
    layout.rows.flat().filter((id) => {
      const own = id.slice(1)
      return isOwn(id) ? !!(preview?.problems[LABEL + own] ?? preview?.problems[OWN + own] ?? preview?.texts[TEXT + own]?.problem) : !!preview?.buttons[id]?.problem
    }),
  )
  const count = layout.rows.flat().length

  function remove(id: string) {
    setAsking(undefined)
    setLayout(take(layout, id))
    const own = isOwn(id) ? ownOf(view, drafts, id.slice(1)) : undefined
    if (own) onEdit(OWN + own.id, { value: defString({ ...own, removed: true }), hidden: false })
    onOpen('')
  }
  function add(b: NewButton) {
    const id = newID()
    onEdit(OWN + id, { value: defString({ kind: b.kind, url: b.kind === 'link' ? b.url : '', screen: b.kind === 'screen' ? b.screen : '', style: '', icon: '', removed: false }), hidden: false })
    onEdit(LABEL + id, { value: b.label, hidden: false })
    if (b.kind === 'text') onEdit(TEXT + id, { value: b.text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/\{/g, '&#123;'), hidden: false })
    setLayout(append(layout, '~' + id, isBack))
    setAdding(false)
    onOpen('~' + id)
  }
  function reset() {
    setAsking(undefined)
    for (const id of layout.rows.flat().filter(isOwn)) {
      const own = ownOf(view, drafts, id.slice(1))
      if (own) onEdit(OWN + own.id, { value: defString({ ...own, removed: true }), hidden: false })
    }
    onEdit(LAYOUT + screen.id, { value: null, hidden: false })
    onOpen('')
  }

  const custom = drafts[LAYOUT + screen.id] ? drafts[LAYOUT + screen.id]!.value !== null : screen.custom
  const removed = layout.off
  const target = (id: string) => view.texts.find((x) => x.key === view.screens.find((s) => s.id === declaredKey(view, id)?.to)?.text)?.title
  const asked = asking && asking !== 'reset' ? asking.id : ''
  const shownOpen = open && layout.rows.flat().includes(open) ? open : ''

  return (
    <section className="card kb-card" aria-label={t('Buttons of this message')}>
      <header className="kb-head">
        <h2>{t('Buttons')}</h2>
        {screen.reply && <span className="pill">{t('Under the chat box')}</span>}
        <span className="kb-spacer" />
        <button type="button" className="ghost icon" title={t('History of the layout')} aria-label={t('History of the layout')} onClick={() => onHistory(LAYOUT + screen.id)}>
          <History aria-hidden />
        </button>
        <button type="button" className="ghost sm" disabled={busy || !custom} onClick={() => (layout.rows.flat().some(isOwn) ? setAsking('reset') : reset())}>
          <RotateCcw aria-hidden /> {t('Default layout')}
        </button>
      </header>
      <p className="hint">{t('Drag to move (on a phone, hold first). Press a button to edit it.')}</p>
      <Grid view={view} drafts={drafts} screen={screen} layout={layout} max={max} open={shownOpen} broken={broken} drag={drag} onOpen={(id) => { setAdding(false); onOpen(id) }} onLayout={setLayout} />
      {preview?.problems[LAYOUT + screen.id] && <p className="field-error" role="alert">{t('This keyboard needs at least one button.')}</p>}
      <button type="button" className="secondary sm kb-add" disabled={busy || adding || !view.own_on || count >= view.limits.total} onClick={() => { onOpen(''); setAdding(true) }}>
        <Plus aria-hidden /> {t('Add a button')}
      </button>
      {!view.own_on && <p className="hint">{t('Your own buttons are switched off in the features.')}</p>}
      {(removed.length > 0 || drag.dragging) && (
        <div className={'kb-shelf' + (drag.dragging?.drop === 'shelf' ? ' over' : '')} data-kb-shelf="">
          <h3>{t('Removed buttons')}</h3>
          {removed.length === 0 && <p className="hint">{t('Drop here to take it off.')}</p>}
          <div className="bt-vars" dir="ltr">
            {removed.map((id) => (
              <button key={id} type="button" className="chip kb-back" data-kb-id={id} title={t('Put it back')} onPointerDown={(e) => drag.start(id, e)} onContextMenu={(e) => e.preventDefault()} onClick={() => { if (!drag.dragged.current) { setLayout(append(layout, id, isBack)); unhide(id) } }}>
                <Plus aria-hidden /> <bdi>{name(id)}</bdi>
              </button>
            ))}
          </div>
        </div>
      )}
      {adding && <AddButton view={view} reply={screen.reply} onAdd={add} onCancel={() => setAdding(false)} />}
      {shownOpen && !adding && (
        <ButtonPanel key={shownOpen} view={view} drafts={drafts} preview={preview} screen={screen} layout={layout} id={shownOpen} max={max} busy={busy} onEdit={onEdit} onLayout={setLayout} onRemove={(id) => setAsking({ id })} onHistory={onHistory} onClose={() => onOpen('')} />
      )}
      {drag.dragging && (
        <div className="kb-ghost" style={{ left: drag.dragging.x, top: drag.dragging.y }} aria-hidden>
          <bdi>{drag.dragging.id === DATA ? t('List from your data') : name(drag.dragging.id)}</bdi>
        </div>
      )}
      <Confirm
        open={!!asked}
        title={t('Remove «{name}»?', { name: asked ? name(asked) : '' })}
        body={isOwn(asked) ? t('Your button leaves this message. Old messages that have it keep working.') : target(asked) ? t('Users will no longer reach «{screen}» from this message. You can put the button back.', { screen: target(asked)! }) : t('Users will no longer be able to do this from this message. You can put the button back.')}
        confirmLabel={t('Take off')}
        onClose={() => setAsking(undefined)}
        onConfirm={() => asked && remove(asked)}
      />
      <Confirm open={asking === 'reset'} title={t('Go back to the default layout?')} body={t('The buttons you added to this message are removed with it.')} confirmLabel={t('Default layout')} onClose={() => setAsking(undefined)} onConfirm={reset} />
    </section>
  )
}
