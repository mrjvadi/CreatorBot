import { useState } from 'react'
import { Pencil, Plus, Sparkles } from 'lucide-react'
import { aiApi, type AIModel } from '../../../aiApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Button, Card, CardHeader, DataTable, EmptyState, ErrorState, Skeleton, StatusChip, useToast, type Column } from '../../../ui'
import { NotRunning } from '../../ai/NotRunning'
import { useAILoad } from '../../ai/useAILoad'
import { usd } from './format'
import { ModelDialog } from './ModelDialog'

export function ModelsCard() {
  const { t } = useT()
  const toast = useToast()
  const [list, reload, set] = useAILoad(aiApi.models, [])
  const [dialog, setDialog] = useState<{ edit: AIModel | null } | null>(null)
  if (list.state === 'off') return <NotRunning onRetry={reload} />
  const models = list.state === 'ok' ? list.data.models : []
  const mono = (s: string) => <bdi dir="ltr" className="mono">{s}</bdi>
  const where = (upstream: string | undefined, model: string) => (
    <span className="ai-model">
      {mono(model)}
      <span className="muted">{mono(upstream ?? '')}</span>
    </span>
  )
  const columns: Column<AIModel>[] = [
    { key: 'alias', header: t('Name'), primary: true, cell: (m) => mono(m.alias) },
    { key: 'status', header: t('Status'), status: true, cell: (m) => <StatusChip tone={m.enabled ? 'ok' : 'neutral'}>{m.enabled ? t('On') : t('Off')}</StatusChip> },
    { key: 'model', header: t('Model'), cell: (m) => where(m.upstream, m.model) },
    { key: 'in', header: t('Input ($/M)'), align: 'end', cell: (m) => usd(m.input_nano_usd_per_mtok) },
    { key: 'out', header: t('Output ($/M)'), align: 'end', cell: (m) => usd(m.output_nano_usd_per_mtok) },
    { key: 'max', header: t('Longest answer'), align: 'end', cell: (m) => n(m.max_output_tokens) },
    { key: 'fallback', header: t('Fallback'), cell: (m) => (m.fallback_model ? where(m.fallback_upstream, m.fallback_model) : '—') },
  ]
  return (
    <Card as="section">
      <CardHeader title={t('Models')} action={<Button size="sm" icon={Plus} disabled={list.state !== 'ok'} onClick={() => setDialog({ edit: null })}>{t('New model')}</Button>} />
      {list.state === 'loading' && <Skeleton.List rows={3} />}
      {list.state === 'error' && <ErrorState error={list.error} onRetry={reload} />}
      {list.state === 'ok' && (
        <DataTable caption={t('Models')} columns={columns} rows={models} rowKey={(m) => m.alias}
          actions={(m) => <Button size="sm" variant="ghost" icon={Pencil} onClick={() => setDialog({ edit: m })}>{t('Edit')}</Button>}
          empty={<EmptyState icon={Sparkles} title={t('No model yet')}>{t('Add a model so bots can use AI.')}</EmptyState>} />
      )}
      {dialog && (
        <ModelDialog edit={dialog.edit} models={models} onClose={() => setDialog(null)} onSaved={(next) => {
          set({ models: next })
          setDialog(null)
          toast('ok', t('Model saved'))
        }} />
      )}
    </Card>
  )
}
