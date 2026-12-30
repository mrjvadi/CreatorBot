// The editor of the pressed button, and every move without dragging.

import { useId } from 'react'
import { ArrowDown, ArrowLeft, ArrowRight, ArrowUp, History, Lock, PowerOff, RotateCcw, Trash2, TriangleAlert, X } from 'lucide-react'
import { useT } from '../../i18n'
import { Field } from '../../ui/form'
import type { Edit, Preview, ScreenItem, View } from '../api'
import { problemText, type Drafts } from '../edit'
import { ColourField } from './ColourField'
import { IconField } from './IconField'
import { OwnFields } from './OwnFields'
import { defString, ICON, LABEL, OWN, STYLE, TEXT, type OwnDef } from './keys'
import { canStep, DATA, isOwn, step, type Layout, type Step } from './layout'
import { buttonOf, colourOf, iconOf, labelOfItem, ownOf, samples, switchedOff } from './model'

const MOVES: { dir: Step; label: string; icon: typeof ArrowUp }[] = [
  { dir: 'up', label: 'Row above', icon: ArrowUp },
  { dir: 'down', label: 'Row below', icon: ArrowDown },
  { dir: 'before', label: 'To the left', icon: ArrowLeft },
  { dir: 'after', label: 'To the right', icon: ArrowRight },
]

const LOCKS = {
  '': 'The bot cannot finish this step without it.',
  back: 'It is the way back; without it users are stuck here.',
  pay: 'Without it users cannot pay or cancel.',
  join: 'Without it users cannot get past the forced join.',
}

export type PanelProps = {
  view: View
  drafts: Drafts
  preview: Preview | undefined
  screen: ScreenItem
  layout: Layout
  id: string
  max: number
  busy: boolean
  onEdit: (key: string, e: Edit) => void
  onLayout: (l: Layout) => void
  onRemove: (id: string) => void
  onHistory: (key: string) => void
  onClose: () => void
}

export function ButtonPanel(p: PanelProps) {
  const { view, drafts, preview, screen, layout, id, max, busy, onEdit } = p
  const { t } = useT()
  const heading = useId()
  const own = isOwn(id) ? ownOf(view, drafts, id.slice(1)) : undefined
  const button = isOwn(id) ? undefined : buttonOf(view, id)
  const labelKey = own ? LABEL + own.id : id
  const problem = preview?.problems[labelKey] ?? preview?.problems[OWN + id.slice(1)] ?? preview?.buttons[id]?.problem ?? (own ? preview?.texts[TEXT + own.id]?.problem : undefined)
  const data = id === DATA
  const value = data ? '' : own ? (own.label ?? own.label_fallback) : labelOfItem(view, drafts, id)
  const setOwn = (change: Partial<OwnDef>) => own && onEdit(OWN + own.id, { value: defString({ ...own, ...change }), hidden: false })
  const colour = colourOf(view, drafts, id)
  const paint = (c: string) => (own ? setOwn({ style: c }) : onEdit(STYLE + id, { value: c === (button?.style ?? '') ? null : c || 'none', hidden: false }))
  const changed = !!button && (button.value !== null || button.color !== '' || !!button.icon || !!drafts[id] || !!drafts[STYLE + id] || !!drafts[ICON + id])

  return (
    <section className="kb-panel" aria-labelledby={heading}>
      <header>
        <h3 id={heading}>{data ? t('List from your data') : <bdi>{value || t('New button')}</bdi>}</h3>
        <button type="button" className="ghost icon" aria-label={t('Close')} onClick={p.onClose}><X aria-hidden /></button>
      </header>
      <div className="kb-moves" role="group" aria-label={t('Move the button')}>
        {MOVES.map((m) => (
          <button key={m.dir} type="button" className="secondary sm" disabled={!canStep(layout, id, m.dir, max)} onClick={() => p.onLayout(step(layout, id, m.dir, max))}>
            <m.icon aria-hidden /> {t(m.label)}
          </button>
        ))}
      </div>
      {switchedOff(view, drafts, id) && <p className="kb-why"><PowerOff aria-hidden /> {t('Switched off in the features; the bot does not send it now.')}</p>}
      {data && <p className="hint">{t('The bot builds these rows from your data, for example: {names}. They move together.', { names: samples(screen).join('، ') })}</p>}
      {!data && (
        <>
          <Field label={t('Name of the button')}>
            <input dir="auto" maxLength={64} value={value} aria-invalid={!!problem} onChange={(e) => onEdit(labelKey, { value: e.target.value, hidden: false })} />
          </Field>
          <ColourField value={colour} danger={screen.confirm} onChange={paint} />
        </>
      )}
      {!data && <IconField icon={iconOf(view, drafts, id)} busy={busy} onChange={(icon) => (own ? setOwn({ icon }) : onEdit(ICON + id, { value: icon || null, hidden: false }))} />}
      {own && <OwnFields view={view} own={own} preview={preview} reply={screen.reply} busy={busy} onDef={setOwn} onEdit={onEdit} />}
      {problem && <p className="field-error" role="alert"><TriangleAlert aria-hidden /> {problemText(problem, t, (x) => x)}</p>}
      {button?.fixed && <p className="kb-why"><Lock aria-hidden /> {t(LOCKS[button.why])}</p>}
      {!data && (
        <div className="btn-row">
          <button type="button" className="danger sm" disabled={busy || !!button?.fixed} onClick={() => p.onRemove(id)}>
            <Trash2 aria-hidden /> {t('Take off')}
          </button>
          {button && (
            <button type="button" className="ghost sm" disabled={busy || !changed} onClick={() => { onEdit(id, { value: null, hidden: button.hidden }); onEdit(STYLE + id, { value: null, hidden: false }); onEdit(ICON + id, { value: null, hidden: false }) }}>
              <RotateCcw aria-hidden /> {t('Use the default')}
            </button>
          )}
          <button type="button" className="ghost sm" onClick={() => p.onHistory(labelKey)}>
            <History aria-hidden /> {t('History')}
          </button>
        </div>
      )}
    </section>
  )
}
