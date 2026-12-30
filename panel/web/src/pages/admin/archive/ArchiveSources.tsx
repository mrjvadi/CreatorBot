import { useState } from 'react'
import { History, Pause, Pencil, Play, Plus, Radio } from 'lucide-react'
import { archive, type Source } from '../../../archiveApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Button, Card, EmptyState, ErrorState, Notice, Skeleton, StatusChip, useToast } from '../../../ui'
import { Progress } from '../../../chart'
import { useLive } from '../shared'
import { sourceErrorText } from './model'
import { BackfillDialog, SourceDialog } from './SourceDialogs'
import { errorOf, useWrite } from './useWrite'

// Share of the walk back already done, from real numbers only: the newest
// post the source has, the oldest handled and where the walk stops.
function walked(s: Source): number | null {
  const until = s.backfill_until_id ?? 0
  if (!s.backfill_active || until <= 0 || s.cursor <= until || s.backfill_cursor <= 0) return null
  return Math.min(100, Math.max(0, (100 * (s.cursor - s.backfill_cursor)) / (s.cursor - until)))
}

function BackfillLine({ s }: { s: Source }) {
  const { t } = useT()
  if (!s.backfill_active) return <dd>{s.backfill_cursor > 0 ? t('Done, down to post {id}', { id: n(s.backfill_cursor) }) : t('Not started')}</dd>
  const pct = walked(s)
  const target = s.backfill_until_id ? t('to post {id}', { id: n(s.backfill_until_id) }) : t('to the first post')
  return (
    <dd>
      <span>{t('Walking back: now at post {at}, {target}', { at: n(s.backfill_cursor), target })}</span>
      {pct !== null && <Progress value={pct} ariaLabel={t('Walk back progress')} label={t('Walk back progress')} valueText={`${n(Math.round(pct))}٪`} />}
    </dd>
  )
}

function SourceCard({ s, onChanged }: { s: Source; onChanged: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const w = useWrite()
  const [edit, setEdit] = useState(false)
  const [back, setBack] = useState(false)
  const running = s.state === 'running'
  const err = sourceErrorText(s, t)
  const toggle = () =>
    w.run('state', async () => {
      await archive.setState(s.id, running ? 'paused' : 'running')
      toast('ok', running ? t('The source is paused') : t('The source is running'))
      onChanged()
    })
  return (
    <Card as="article" className="ar-source">
      <div className="ar-source-head">
        <h3 className="ar-h3"><bdi dir="ltr">{s.handle}</bdi></h3>
        <StatusChip tone={running ? 'ok' : 'warn'} icon={running ? Radio : Pause}>{running ? t('Running') : t('Paused')}</StatusChip>
      </div>
      <dl className="ar-facts">
        <div><dt>{t('Reading account')}</dt><dd><bdi dir="ltr">{s.account}</bdi></dd></div>
        <div><dt>{t('Speed')}</dt><dd>{t('{n} posts a minute', { n: n(s.rate_per_min) })}</dd></div>
        <div><dt>{t('Newest post handled')}</dt><dd>{s.cursor > 0 ? n(s.cursor, { useGrouping: false }) : t('None yet')}</dd></div>
        <div className="ar-wide"><dt>{t('Older posts')}</dt><BackfillLine s={s} /></div>
      </dl>
      {err && (
        <Notice tone="warn" title={err}>
          {s.last_error && <bdi dir="ltr" className="ar-raw">{s.last_error}</bdi>}
        </Notice>
      )}
      <div className="ar-actions">
        <Button variant="secondary" icon={running ? Pause : Play} loading={w.busy === 'state'} onClick={toggle}>{running ? t('Pause') : t('Resume')}</Button>
        <Button variant="secondary" icon={History} onClick={() => setBack(true)}>{t('Older posts button')}</Button>
        <Button variant="ghost" icon={Pencil} onClick={() => setEdit(true)}>{t('Edit')}</Button>
      </div>
      {errorOf(w.error, 'state') && <p className="ar-err" role="alert">{errorOf(w.error, 'state')}</p>}
      <SourceDialog open={edit} source={s} onClose={() => setEdit(false)} onSaved={onChanged} />
      <BackfillDialog open={back} source={s} onClose={() => setBack(false)} onSaved={onChanged} />
    </Card>
  )
}

export function ArchiveSources() {
  const { t } = useT()
  const list = useLive(() => archive.sources(), [], 15_000)
  const [adding, setAdding] = useState(false)
  if (list.loading) return <Skeleton.List rows={2} />
  if (list.error || !list.data) return <ErrorState error={list.error} onRetry={list.reload} />
  const sources = list.data.sources
  const add = <Button variant="primary" icon={Plus} onClick={() => setAdding(true)}>{t('Add a source')}</Button>
  return (
    <>
      <div className="ar-bar">
        <p className="muted">{t('Each source is a channel read by one Telegram account.')}</p>
        {sources.length > 0 && add}
      </div>
      {sources.length === 0 ? (
        <EmptyState icon={Radio} title={t('No source channel yet')} action={add}>{t('Add the channel the archive should read; its posts are checked, titled and forwarded to the central group.')}</EmptyState>
      ) : (
        <div className="ar-sources">{sources.map((s) => <SourceCard key={s.id} s={s} onChanged={list.reload} />)}</div>
      )}
      <SourceDialog open={adding} onClose={() => setAdding(false)} onSaved={list.reload} />
    </>
  )
}
