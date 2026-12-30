// The AI service (aigate) through the hub. Money is integer nano-TON or
// nano-USD; the shapes are platform-contracts/ai/v1.
import { call } from './api'

export type AIModel = {
  alias: string
  upstream: string
  model: string
  fallback_upstream?: string
  fallback_model?: string
  input_nano_usd_per_mtok: number
  output_nano_usd_per_mtok: number
  max_output_tokens: number
  enabled: boolean
}
export type AISettings = {
  enabled: boolean
  markup_bp: number
  rate_nano_usd_per_ton: number
  rate_ttl_seconds: number
  rate_set_unix?: number
  platform_day_ceiling_nano_usd: number
  requests_per_minute: number
}
export type AISettingsView = { settings: AISettings; now_unix: number }
export type AITokens = { input_tokens: number; output_tokens: number }
export type AICustomer = { payer: string; calls: number; price_nano: number; cost_nano_usd: number; usage: AITokens }
export type AIUsage = { customers: AICustomer[]; lost_calls: number; lost_nano_usd: number; mismatches: number }

export type AIPrice = { alias: string; input_nano_per_mtok: number; output_nano_per_mtok: number; max_output_tokens: number }
export type BotAI = {
  on: boolean
  enabled: boolean // the owner's switch
  service_on: boolean // the operator's switch
  prices_available: boolean
  balance: 'ok' | 'empty' | 'unknown'
  balance_nano: number
  models: AIPrice[]
  daily_limit_nano?: number
  today_nano: number
  month_calls: number
  month_nano: number
  month_usage: AITokens
}

const bot = (id: string) => `/api/instances/${encodeURIComponent(id)}/ai`

export const aiApi = {
  models: () => call<{ models: AIModel[] }>('GET', '/api/admin/ai/models'),
  saveModel: (m: AIModel) => call<{ models: AIModel[] }>('POST', '/api/admin/ai/models', m),
  settings: () => call<AISettingsView>('GET', '/api/admin/ai/settings'),
  saveSettings: (settings: AISettings, newRate: boolean) => call<AISettingsView>('POST', '/api/admin/ai/settings', { settings, new_rate: newRate }),
  usage: (days: number) => call<AIUsage>('GET', `/api/admin/ai/usage?days=${days}`),
  botStatus: (id: string) => call<BotAI>('GET', bot(id)),
  botSwitch: (id: string, enabled: boolean, dailyLimitNano: number) => call<BotAI>('POST', bot(id), { enabled, daily_limit_nano: dailyLimitNano }),
}
