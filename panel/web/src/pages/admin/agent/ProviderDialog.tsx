import { useState, type FormEvent } from 'react'
import { agentProviders, PROVIDER_KINDS, type Provider, type ProviderKind } from '../../../agentProvidersApi'
import { useT } from '../../../i18n'
import { Button, Dialog, Field, Notice, Select, Switch, TextInput, useErrorText } from '../../../ui'
import { useFieldText } from './fieldText'
import { providerChange, providerProblems, type ProviderDraft } from './providerRules'
import { KIND_TITLES } from './providerWords'
import { useAttempt } from './useAttempt'

type Props = { provider: Provider | null; items: Provider[]; sealReady: boolean; onClose: () => void; onSaved: () => void }

const FAILURES: Record<string, string> = {
  too_many: 'There is room for 30 services at most.',
  no_seal_key: 'The key cannot be stored: the agent service has no sealing key.',
}

export function ProviderDialog({ provider, items, sealReady, onClose, onSaved }: Props) {
  const { t } = useT()
  const words = useErrorText()
  const [draft, setDraft] = useState<ProviderDraft>(() => ({
    kind: provider?.kind ?? 'chat', name: provider?.name ?? '', base_url: provider?.base_url ?? '', model: provider?.model ?? '',
    enabled: provider?.enabled ?? true, key: '', removeKey: false,
  }))
  const { busy, fields, failure, attempt, clear } = useAttempt()
  const edit = (patch: Partial<ProviderDraft>) => {
    clear()
    setDraft({ ...draft, ...patch })
  }
  const submit = (e?: FormEvent) => {
    e?.preventDefault()
    const change = providerChange(draft, provider)
    const position = items.filter((p) => p.kind === draft.kind).length
    void attempt(() => (provider ? agentProviders.change(provider.id, change) : agentProviders.add({ ...change, position })), onSaved, providerProblems(draft, provider))
  }
  return (
    <Dialog open onClose={onClose} title={t(provider ? 'Edit the service' : 'Add a service')} actions={
      <>
        <Button variant="ghost" onClick={onClose}>{t('Cancel')}</Button>
        <Button loading={busy} onClick={() => submit()}>{t('Save')}</Button>
      </>
    }>
      <form onSubmit={submit} autoComplete="off">
        <Fields draft={draft} edit={edit} fields={fields} provider={provider} sealReady={sealReady} />
        <button type="submit" hidden />
      </form>
      {failure && <Notice tone="error">{words(FAILURES[failure] ?? failure)}</Notice>}
    </Dialog>
  )
}

type FieldsProps = { draft: ProviderDraft; edit: (p: Partial<ProviderDraft>) => void; fields: Record<string, string>; provider: Provider | null; sealReady: boolean }

function Fields({ draft, edit, fields, provider, sealReady }: FieldsProps) {
  const { t } = useT()
  const error = useFieldText(fields)
  const moved = !!provider?.has_key && (provider.base_url !== draft.base_url.trim() || provider.kind !== draft.kind)
  const keyHint = !sealReady ? 'No key can be stored yet.' : moved ? 'The address or kind changed: type the key again.' : provider?.has_key ? 'Has a key. Leave empty to keep it.' : 'Left empty if the service needs none.'
  return (
    <>
      <Field label={t('Used for')} error={error('kind')}>
        <Select value={draft.kind} onChange={(e) => edit({ kind: e.target.value as ProviderKind })}>
          {PROVIDER_KINDS.map((k) => <option key={k} value={k}>{t(KIND_TITLES[k])}</option>)}
        </Select>
      </Field>
      <Field label={t('Name')} error={error('name')}>
        <TextInput dir="auto" value={draft.name} onChange={(e) => edit({ name: e.target.value })} />
      </Field>
      <Field label={t('Service address')} hint={t('Starts with https:// and usually ends with /v1.')} error={error('base_url')}>
        <TextInput ltr inputMode="url" value={draft.base_url} onChange={(e) => edit({ base_url: e.target.value })} />
      </Field>
      <Field label={t('Model name')} error={error('model')}>
        <TextInput ltr value={draft.model} onChange={(e) => edit({ model: e.target.value })} />
      </Field>
      <Field label={t('Key')} hint={t(keyHint)} error={error('key')}>
        <TextInput ltr type="password" autoComplete="new-password" disabled={!sealReady || draft.removeKey} value={draft.key} onChange={(e) => edit({ key: e.target.value })} />
      </Field>
      <div className="agn-switches">
        {provider?.has_key && <Switch label={t('Delete the stored key')} checked={draft.removeKey} onChange={(removeKey) => edit({ removeKey, key: '' })} />}
        <Switch label={t('In use')} checked={draft.enabled} onChange={(enabled) => edit({ enabled })} />
      </div>
    </>
  )
}
