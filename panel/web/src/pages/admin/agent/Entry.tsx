import { useState } from 'react'
import { BookOpen } from 'lucide-react'
import { agentKnowledge, type EntryDetail, type Verdict } from '../../../agentKnowledgeApi'
import { useT } from '../../../i18n'
import { Link, n, when } from '../../../lib'
import { Button, Card, CardHeader, Confirm, EmptyState, ErrorState, Field, Select, Skeleton, StatusChip, Switch, Textarea, TextInput, useErrorText } from '../../../ui'
import { useFail } from '../shared'
import { EntrySources } from './EntrySources'
import { useFieldText } from './fieldText'
import { KIND_LABELS, VERDICTS } from './knowledgeWords'
import { AGENT } from './route'
import { SaveBar } from './SaveBar'
import { useEntry, type EntryState } from './useEntry'
import { useLeaveGuard } from './useLeaveGuard'
import { Words } from './Words'

const LIST = AGENT + '/knowledge'

export function EntryPage({ id }: { id: string }) {
  const { t } = useT()
  const state = useEntry(id)
  const guard = useLeaveGuard(state.dirty, `${LIST}/${id}`)
  const { entry, error, missing, reload } = state
  return (
    <div className="agn-stack">
      <Link to={LIST} className="agn-back">{t('Back to {page}', { page: t('Knowledge') })}</Link>
      {missing && <Card><EmptyState icon={BookOpen} title={t('This entry is not in the bank')} /></Card>}
      {!missing && !entry && (error ? <ErrorState error={error} onRetry={reload} /> : <Skeleton.Page />)}
      {entry && (
        <>
          <Head state={state} entry={entry} />
          <div className="agn-cols">
            <Correction state={state} entry={entry} />
            <EntrySources entry={entry} />
          </div>
          <SaveBar state={state} />
        </>
      )}
      <Confirm
        open={guard.leavingTo !== null}
        title={t('Leave without saving?')}
        consequence={t('Your correction has not been saved.')}
        confirmLabel={t('Leave')}
        onConfirm={guard.leave}
        onClose={guard.stay}
      />
    </div>
  )
}

function Head({ state, entry }: { state: EntryState; entry: EntryDetail }) {
  const { t } = useT()
  const words = useErrorText()
  const verdict = entry.verdict ? VERDICTS[entry.verdict] : null
  return (
    <Card as="section">
      <CardHeader title={<bdi dir="auto">{entry.subject || entry.question}</bdi>}
        action={<span className="chips">
          {verdict && <StatusChip tone={verdict.tone}>{t(verdict.label)}</StatusChip>}
          {entry.locked && <StatusChip tone="info">{t('Locked')}</StatusChip>}
        </span>} />
      <p className="agn-text" dir="auto">{entry.question}</p>
      <dl className="agn-facts">
        {entry.topic && <div><dt>{t('Topic')}</dt><dd dir="auto">{entry.topic}</dd></div>}
        <div><dt>{t('Kind')}</dt><dd>{t(KIND_LABELS[entry.kind] ?? entry.kind)}</dd></div>
        <div><dt>{t('Confidence')}</dt><dd>{n(Math.round(entry.confidence * 100))}٪</dd></div>
        <div><dt>{t('Learned')}</dt><dd>{when(entry.learned_at, 'date')}</dd></div>
        <div><dt>{t('Last checked')}</dt><dd>{when(entry.checked_at, 'relative')}</dd></div>
        <div><dt>{t('Good until')}</dt><dd>{when(entry.expires_at, 'relative')}</dd></div>
        {entry.changed_at && <div><dt>{t('Answer changed')}</dt><dd>{when(entry.changed_at, 'date')}</dd></div>}
        <div><dt>{t('Times given')}</dt><dd>{n(entry.hits)}</dd></div>
      </dl>
      <div className="agn-buttons">
        <Button size="sm" variant="secondary" loading={state.refreshing} disabled={entry.locked || state.dirty} onClick={() => void state.refresh()}>{t('Check again now')}</Button>
        <Remove id={entry.id} />
      </div>
      {state.refreshing && <p className="agn-sub" aria-live="polite">{t('Checking… this may take a few minutes.')}</p>}
      {entry.locked && <p className="agn-sub">{t('A locked entry is never changed by itself.')}</p>}
      {state.refreshError && <p className="agn-error" role="alert">{words(state.refreshError)}</p>}
    </Card>
  )
}

function Remove({ id }: { id: number }) {
  const { t } = useT()
  const fail = useFail()
  const [asking, setAsking] = useState(false)
  const [busy, setBusy] = useState(false)
  const remove = async () => {
    setBusy(true)
    try {
      await agentKnowledge.remove(id)
      window.location.hash = LIST
    } catch (e) {
      fail(e)
      setBusy(false)
      setAsking(false)
    }
  }
  return (
    <>
      <Button size="sm" variant="danger" onClick={() => setAsking(true)}>{t('Delete')}</Button>
      <Confirm open={asking} title={t('Delete this entry?')} consequence={t('The agent will search again the next time it is asked.')}
        confirmLabel={t('Delete')} busy={busy} onConfirm={() => void remove()} onClose={() => setAsking(false)} />
    </>
  )
}

function Correction({ state, entry }: { state: EntryState; entry: EntryDetail }) {
  const { t } = useT()
  const error = useFieldText(state.fields)
  const draft = state.draft
  if (!draft) return null
  return (
    <Card as="section">
      <CardHeader title={t('Answer')} lead={t('Correct it here; lock it so a later check does not undo your correction.')} />
      {entry.kind === 'claim' && (
        <Field label={t('Verdict')} error={error('verdict')}>
          <Select value={draft.verdict} onChange={(e) => state.edit({ verdict: e.target.value as Verdict })}>
            {Object.entries(VERDICTS).map(([id, v]) => <option key={id} value={id}>{t(v.label)}</option>)}
          </Select>
        </Field>
      )}
      <Field label={t('Answer text')} hint={t('After a correction, exactly what you type is given.')} error={error('answer')}>
        <Textarea dir="auto" rows={7} value={draft.answer} onChange={(e) => state.edit({ answer: e.target.value })} />
      </Field>
      {entry.kind === 'claim' && (
        <Field label={t('The correct version')} error={error('correct_text')}>
          <Textarea dir="auto" rows={3} value={draft.correct_text} onChange={(e) => state.edit({ correct_text: e.target.value })} />
        </Field>
      )}
      {entry.topic !== undefined && <FoundBy state={state} />}
      <div className="agn-switches">
        <Switch label={t('Lock')} checked={draft.locked} onChange={(locked) => state.edit({ locked })} />
      </div>
    </Card>
  )
}

// What a shared answer is found by.
function FoundBy({ state }: { state: EntryState }) {
  const { t } = useT()
  const error = useFieldText(state.fields)
  const draft = state.draft
  if (!draft) return null
  return (
    <>
      <Field label={t('Topic')} error={error('topic')}>
        <TextInput dir="auto" value={draft.topic ?? ''} onChange={(e) => state.edit({ topic: e.target.value })} />
      </Field>
      <Words label={t('Keywords')} hint={t('Up to 12, separated by commas.')} error={error('keywords')} value={draft.keywords ?? []} onChange={(keywords) => state.edit({ keywords })} />
    </>
  )
}
