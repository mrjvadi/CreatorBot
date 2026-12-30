import type { ReactNode } from 'react'
import type { Lock } from './api'

/**
 * For a host with no bot token of its own (platformbots: a member-bot pool
 * checks the channel). A channel is then its number, a button title and the
 * owner's own invite link; there are no limits, and a channel that cannot be
 * checked lets people through. Each string is an English sentence of the host's
 * dictionary.
 */
export type LocksVariant = {
  title: string
  sub: string
  addHint: string
  channelHint: string
  verdictOk: string
  verdictBad: string
  unchecked: string
  meta?: (lock: Lock) => ReactNode
  top?: ReactNode
}
