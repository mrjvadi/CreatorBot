// The AI services the agent asks (nilagent/API-2.md, "Providers").
import { agent } from './agentApi'

export const PROVIDER_KINDS = ['chat', 'image', 'speech', 'transcribe', 'vision'] as const
export type ProviderKind = (typeof PROVIDER_KINDS)[number]
export type Provider = {
  id: number
  kind: ProviderKind
  name: string
  base_url: string
  model: string
  enabled: boolean
  position: number
  has_key: boolean
}
/** key is write-only: left out keeps it, "" removes it */
export type ProviderChange = Partial<Omit<Provider, 'id' | 'has_key'>> & { key?: string }
export type ProviderTest = { ok: boolean; ms: number; error: string }

export const agentProviders = {
  list: () => agent<{ seal_ready: boolean; items: Provider[] }>('GET', '/providers'),
  add: (p: ProviderChange) => agent<Provider>('POST', '/providers', p),
  change: (id: number, p: ProviderChange) => agent<Provider>('PUT', `/providers/${id}`, p),
  remove: (id: number) => agent<unknown>('DELETE', `/providers/${id}`),
  test: (id: number) => agent<ProviderTest>('POST', `/providers/${id}/test`),
}
