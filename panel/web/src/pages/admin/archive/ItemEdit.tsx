import { useState } from 'react'
import { Save } from 'lucide-react'
import { archive, type ReviewGroup, type ReviewItem } from '../../../archiveApi'
import { useT } from '../../../i18n'
import { Button, Field, Select, TextInput } from '../../../ui'
import { qualityNumber } from './groups'
import { errorOf, useWrite } from './useWrite'

const QUALITIES = [0, 480, 720, 1080, 2160]
const num = (v: string): number | undefined => Math.max(0, Math.trunc(Number(v))) || undefined

// The small inline form for one file whose season, episode or quality is wrong.
// The title, kind and year stay the group's: the title is said once.
export function ItemEdit({ group, item, onClose, onDone }: { group: ReviewGroup; item: ReviewItem; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const w = useWrite()
  const [season, setSeason] = useState(item.season ? String(item.season) : '')
  const [episode, setEpisode] = useState(item.episode ? String(item.episode) : '')
  const [quality, setQuality] = useState(qualityNumber(item.quality))
  const save = async () => {
    const meta = { kind: group.kind, title: group.title, year: group.year, season: num(season), episode: num(episode), quality: quality ? `${quality}p` : undefined }
    if (await w.run('edit', () => archive.fix(item.id, meta))) onDone()
  }
  return (
    <div className="ar-edit" role="group" aria-label={t('Edit this file')}>
      {item.file_name && <bdi dir="ltr" className="ar-edit-file muted">{item.file_name}</bdi>}
      <div className="ar-edit-fields">
        <Field label={t('Season')}><TextInput ltr type="number" inputMode="numeric" min={0} value={season} onChange={(e) => setSeason(e.target.value)} /></Field>
        <Field label={t('Episode')}><TextInput ltr type="number" inputMode="numeric" min={0} value={episode} onChange={(e) => setEpisode(e.target.value)} /></Field>
        <Field label={t('Quality')}>
          <Select value={quality} onChange={(e) => setQuality(Number(e.target.value))}>
            {QUALITIES.map((q) => <option key={q} value={q}>{q ? `${q}p` : t('Unknown')}</option>)}
          </Select>
        </Field>
      </div>
      <div className="ar-actions">
        <Button size="sm" variant="primary" icon={Save} loading={w.busy === 'edit'} onClick={save}>{t('Save')}</Button>
        <Button size="sm" variant="ghost" onClick={onClose}>{t('Cancel')}</Button>
      </div>
      {errorOf(w.error, 'edit') && <p className="ar-err" role="alert">{errorOf(w.error, 'edit')}</p>}
    </div>
  )
}
