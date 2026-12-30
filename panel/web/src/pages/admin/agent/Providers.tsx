import { useState, type ReactNode } from 'react'
import { ArrowDown, ArrowUp } from 'lucide-react'
import { agentProviders, PROVIDER_KINDS, type Provider, type ProviderTest } from '../../../agentProvidersApi'
import { useT } from '../../../i18n'
import { Button, Card, CardHeader, Confirm, ErrorState, IconButton, Notice, Skeleton, StatusChip } from '../../../ui'
import { useFail, useLive } from '../shared'
import { ProviderDialog } from './ProviderDialog'
import { KIND_TITLES, TEST_ERRORS } from './providerWords'
import { useDuration } from './useDuration'

export function ProvidersTab({ model }: { model?: string }) {
  const { t } = useT()
  const list = useLive(agentProviders.list, [])
  const [editing, setEditing] = useState<Provider | 'new' | null>(null)
  if (list.loading && !list.data) return <Card><Skeleton.List rows={4} /></Card>
  if (!list.data) return <ErrorState error={list.error} onRetry={list.reload} />
  const { items, seal_ready } = list.data
  return (
    <div className="agn-stack">
      {!seal_ready && <Notice tone="warn">{t('No key can be stored yet: the agent service has no sealing key (SEAL_KEY). Services without a key can still be added.')}</Notice>}
      <div className="agn-bar">
        <p className="agn-sub">{t('Each kind is tried from the top. If one fails, the next is asked.')}</p>
        <Button size="sm" onClick={() => setEditing('new')}>{t('Add a service')}</Button>
      </div>
      {PROVIDER_KINDS.map((kind) => {
        const of = items.filter((p) => p.kind === kind)
        if (of.length === 0 && kind !== 'chat') return null
        return <Kind key={kind} kind={kind} list={of} model={model} onEdit={setEditing} reload={list.reload} />
      })}
      {editing && (
        <ProviderDialog provider={editing === 'new' ? null : editing} items={items} sealReady={seal_ready}
          onClose={() => setEditing(null)} onSaved={() => { setEditing(null); list.reload() }} />
      )}
    </div>
  )
}

type KindProps = { kind: keyof typeof KIND_TITLES; list: Provider[]; model?: string; onEdit: (p: Provider) => void; reload: () => void }

function Kind({ kind, list, model, onEdit, reload }: KindProps) {
  const { t } = useT()
  const fail = useFail()
  const [busy, setBusy] = useState(false)
  // Positions are renumbered as shown, so equal ones cannot keep their place.
  const move = async (from: number, to: number) => {
    const next = [...list]
    const [moved] = next.splice(from, 1)
    if (!moved) return
    next.splice(to, 0, moved)
    setBusy(true)
    try {
      for (const [position, p] of next.entries()) {
        if (p.position !== position) await agentProviders.change(p.id, { position })
      }
    } catch (e) {
      fail(e)
    }
    reload()
    setBusy(false)
  }
  return (
    <Card as="section">
      <CardHeader title={t(KIND_TITLES[kind])} lead={kind === 'vision' ? t('Kept for later; not used yet.') : undefined} />
      <ol className="agn-rows">
        {list.map((p, i) => (
          <Row key={p.id} provider={p} onEdit={() => onEdit(p)} reload={reload}>
            <IconButton size="sm" icon={ArrowUp} label={t('Move up')} disabled={busy || i === 0} onClick={() => void move(i, i - 1)} />
            <IconButton size="sm" icon={ArrowDown} label={t('Move down')} disabled={busy || i === list.length - 1} onClick={() => void move(i, i + 1)} />
          </Row>
        ))}
        {kind === 'chat' && (
          <li>
            <div>
              <b>{t('Built-in free service')}</b> <StatusChip tone="info">{t('Last resort')}</StatusChip>
              <p className="agn-sub">{t('Asked when no service above answers. It cannot be removed.')}{model ? <> <bdi dir="ltr">{model}</bdi></> : null}</p>
            </div>
          </li>
        )}
      </ol>
    </Card>
  )
}

function Row({ provider, onEdit, reload, children }: { provider: Provider; onEdit: () => void; reload: () => void; children: ReactNode }) {
  const { t } = useT()
  const duration = useDuration()
  const fail = useFail()
  const [testing, setTesting] = useState(false)
  const [result, setResult] = useState<ProviderTest | null>(null)
  const [asking, setAsking] = useState(false)
  const [busy, setBusy] = useState(false)
  const run = async (write: () => Promise<unknown>) => {
    setBusy(true)
    try {
      await write()
      reload()
    } catch (e) {
      fail(e)
    }
    setBusy(false)
    setAsking(false)
  }
  const test = async () => {
    setTesting(true)
    setResult(null)
    try {
      setResult(await agentProviders.test(provider.id))
    } catch (e) {
      fail(e)
    }
    setTesting(false)
  }
  return (
    <li>
      <div>
        <b dir="auto">{provider.name}</b>{' '}
        <StatusChip tone={provider.enabled ? 'ok' : 'neutral'}>{t(provider.enabled ? 'On' : 'Off')}</StatusChip>
        {provider.has_key && <StatusChip tone="info">{t('Has a key')}</StatusChip>}
        <p className="agn-sub"><bdi dir="ltr">{provider.model}</bdi></p>
        <p className="agn-sub"><bdi dir="ltr">{provider.base_url}</bdi></p>
        <p role="status" className={result && !result.ok ? 'agn-error' : 'agn-good'}>
          {result && (result.ok ? t('It answered in {time}.', { time: duration(result.ms) }) : t(TEST_ERRORS[result.error] ?? 'The service had an error.'))}
        </p>
      </div>
      <div className="agn-buttons">
        {children}
        <Button size="sm" variant="secondary" loading={testing} onClick={() => void test()}>{t('Test it')}</Button>
        <Button size="sm" variant="ghost" disabled={busy} onClick={() => void run(() => agentProviders.change(provider.id, { enabled: !provider.enabled }))}>{t(provider.enabled ? 'Turn off' : 'Turn on')}</Button>
        <Button size="sm" variant="ghost" onClick={onEdit}>{t('Edit')}</Button>
        <Button size="sm" variant="ghost" onClick={() => setAsking(true)}>{t('Remove')}</Button>
      </div>
      <Confirm
        open={asking}
        title={t('Remove this service?')}
        consequence={t('Its address and key are deleted.')}
        confirmLabel={t('Remove')}
        busy={busy}
        onConfirm={() => void run(() => agentProviders.remove(provider.id))}
        onClose={() => setAsking(false)}
      />
    </li>
  )
}
