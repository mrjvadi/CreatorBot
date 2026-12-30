import { call } from './api'

// The member-bot pool (owner changes it; a token only ever goes up).

export type PoolBot = {
  id?: number
  username: string
  chats: number
  checks_per_hour: number
  healthy: boolean
  source?: 'env' | 'panel'
  suggest?: boolean
  // Absent from a member service that has no helper bots yet: a member bot only.
  roles?: BotRole[]
  posts_per_hour?: number
  poster_chats?: number
  emoji_groups?: Capability
  emoji_channels?: Capability
  icon_groups?: Capability
  icon_channels?: Capability
  probed_at?: string
}

export type BotRole = 'member' | 'poster'
export type Capability = 'yes' | 'no' | 'unknown'
export type ProbeReply = { bot: PoolBot; groups_reason?: string; channels_reason?: string }

export type Removal = {
  chats: number
  campaigns: string[]
  campaigns_checked: boolean
  lock_chats: number
  publisher_channels: number
  unchecked: number
}

const base = '/api/admin/member-bots'

export const memberBots = {
  list: () => call<{ bots: PoolBot[]; manageable?: boolean; poster_on?: boolean }>('GET', base),
  add: (token: string, roles: { member: boolean; poster: boolean }) =>
    call<{ bot: PoolBot }>('POST', base, { token, poster: roles.poster, no_member: !roles.member }),
  roles: (id: number, member: boolean, poster: boolean) => call<{ bot: PoolBot }>('POST', `${base}/${id}/roles`, { member, poster }),
  probe: (id: number) => call<ProbeReply>('POST', `${base}/${id}/probe`, {}),
  posterSwitch: (on: boolean) => call<{ on: boolean }>('POST', `${base}/poster`, { on }),
  test: (id: number) => call<{ bot: PoolBot }>('POST', `${base}/${id}/test`, {}),
  suggest: (id: number, enabled: boolean) => call<{ bot: PoolBot }>('POST', `${base}/${id}/suggest`, { enabled }),
  removal: (id: number) => call<Removal>('GET', `${base}/${id}/removal`),
  remove: (id: number, confirm: boolean) => call<{ bot: PoolBot }>('POST', `${base}/${id}/remove`, { confirm }),
}
