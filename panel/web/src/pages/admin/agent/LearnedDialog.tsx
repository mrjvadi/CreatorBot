import { useState } from 'react'
import { agentLearned, type Learned } from '../../../agentLearnedApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Button, Dialog, Field, Notice, Textarea, useErrorText } from '../../../ui'
import { ANSWER_MOST, MOST_ANSWERS } from './learnedWords'
import { characters } from './rules'
import { useAttempt } from './useAttempt'

const STEP_NAMES = ['The first time', 'Said again', 'The last time']

// Edits the ready answers: one list, or three for rudeness.
export function LearnedDialog({ entry, onClose, onSaved }: { entry: Learned; onClose: () => void; onSaved: () => void }) {
  const { t } = useT()
  const words = useErrorText()
  const rude = entry.rude > 0
  const [lists, setLists] = useState<string[][]>(() => (rude ? [0, 1, 2].map((i) => entry.steps[i] ?? []) : [entry.answers]))
  const { busy, fields, failure, attempt, clear } = useAttempt()
  const max = ANSWER_MOST
  const clean = lists.map((l) => l.map((a) => a.trim()).filter(Boolean))
  const fits = clean.every((l) => l.length >= 1 && l.length <= MOST_ANSWERS && l.every((a) => characters(a) <= max))
  const set = (i: number, next: string[]) => {
    clear()
    setLists(lists.map((l, j) => (j === i ? next : l)))
  }
  const save = () => void attempt(() => agentLearned.change(entry.id, rude ? { steps: clean } : { answers: clean[0] }), onSaved)
  return (
    <Dialog open onClose={onClose} title={t('Edit answers')} actions={
      <>
        <Button variant="ghost" onClick={onClose}>{t('Cancel')}</Button>
        <Button loading={busy} disabled={!fits} onClick={save}>{t('Save')}</Button>
      </>
    }>
      <p className="agn-sub">{t('One of these is picked each time. Each up to {max} characters, without links or @.', { max: n(max) })}</p>
      {lists.map((list, i) => <AnswerList key={i} title={rude ? t(STEP_NAMES[i] ?? '') : t('Ready answers')} list={list} max={max} onChange={(next) => set(i, next)} />)}
      {!fits && <Notice tone="warn">{t('Each list needs 1 to 40 answers within the length.')}</Notice>}
      {(fields.answers || fields.steps) && <Notice tone="error">{t('An answer was not accepted: no links, no @, no secrets, and English digits.')}</Notice>}
      {failure && <Notice tone="error">{words(failure)}</Notice>}
    </Dialog>
  )
}

function AnswerList({ title, list, max, onChange }: { title: string; list: string[]; max: number; onChange: (l: string[]) => void }) {
  const { t } = useT()
  return (
    <fieldset className="agn-answers">
      <legend>{title}</legend>
      {list.map((answer, i) => (
        <div key={i} className="agn-answer">
          <Field label={t('Answer {n}', { n: n(i + 1) })} error={characters(answer.trim()) > max ? t('At most {max} characters.', { max: n(max) }) : null}>
            <Textarea dir="auto" rows={2} value={answer} onChange={(e) => onChange(list.map((a, j) => (j === i ? e.target.value : a)))} />
          </Field>
          <Button size="sm" variant="ghost" onClick={() => onChange(list.filter((_, j) => j !== i))}>{t('Remove')}</Button>
        </div>
      ))}
      {list.length < MOST_ANSWERS && <Button size="sm" variant="secondary" onClick={() => onChange([...list, ''])}>{t('Add an answer')}</Button>}
    </fieldset>
  )
}
