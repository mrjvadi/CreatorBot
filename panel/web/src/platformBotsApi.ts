import { call } from './api'

export type PlatformBot = { bot: 'creator' | 'wallet' | 'ads'; path: string }
export type PlatformBots = { configured: boolean; items: PlatformBot[]; agent_buttons?: string }

export const platformBots = {
  list: () => call<PlatformBots>('GET', '/api/admin/platform-bots'),
  importHistory: (bot: string) => call<{ found: number; added: number }>('POST', `/api/admin/platform-bots/${bot}/history`),
}
