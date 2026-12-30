import type { Provider, ProviderChange, ProviderKind } from '../../../agentProvidersApi'
import { characters, type FieldErrors } from './rules'

export type ProviderDraft = { kind: ProviderKind; name: string; base_url: string; model: string; enabled: boolean; key: string; removeKey: boolean }

// The key goes only when typed or when it is to be removed.
export function providerChange(d: ProviderDraft, old: Provider | null): ProviderChange {
  const change: ProviderChange = { kind: d.kind, name: d.name.trim(), base_url: d.base_url.trim(), model: d.model.trim(), enabled: d.enabled }
  if (old?.has_key && d.removeKey) change.key = ''
  else if (d.key.trim()) change.key = d.key.trim()
  return change
}

export function providerProblems(d: ProviderDraft, old: Provider | null): FieldErrors {
  const out: FieldErrors = {}
  const change = providerChange(d, old)
  const within = (s: string, max: number) => characters(s) >= 1 && characters(s) <= max
  if (!within(d.name.trim(), 60)) out.name = 'From 1 to 60 characters.'
  if (!within(d.base_url.trim(), 300) || !/^https?:\/\/[^/@\s]+(\/\S*)?$/.test(d.base_url.trim())) out.base_url = 'Write a web address without a user name in it.'
  if (!within(d.model.trim(), 200)) out.model = 'From 1 to 200 characters.'
  if (characters(d.key) > 500) out.key = 'At most 500 characters.'
  const moved = !!old?.has_key && (old.base_url !== d.base_url.trim() || old.kind !== d.kind)
  if (moved && change.key === undefined) out.key = 'The address or kind changed: type the key again.'
  return out
}
