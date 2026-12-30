import type { VersionInfo, VersionState } from '../../api'

// Pure rules of the operator's release actions, so the page and its tests
// agree on what a button may do. Creator enforces the same rules; this only
// decides what to offer and which words to say before asking.

/** What a row may do, from the release and the other releases of its product. */
export type RowActions = {
  show: boolean // dev -> released
  hide: boolean // released -> dev
  withdraw: boolean // dev or released -> withdrawn
  restore: boolean // withdrawn -> dev
}

export function rowActions(v: VersionInfo): RowActions {
  return {
    show: v.state === 'dev',
    hide: v.state === 'released',
    withdraw: v.state !== 'withdrawn',
    restore: v.state === 'withdrawn',
  }
}

/** Plans that still sell the release and must move before it can be hidden. */
export function blockingPlans(v: VersionInfo) {
  return v.plans.filter((p) => !p.archived)
}

/** Why hiding or withdrawing is impossible right now, or '' when it is not. */
export function hideBlock(v: VersionInfo): 'floor' | 'plans' | '' {
  if (v.is_floor) return 'floor'
  return blockingPlans(v).length > 0 ? 'plans' : ''
}

/** What "delete" will do, said before the operator confirms. */
export function deleteEffect(v: VersionInfo): 'delete' | 'withdraw' | 'floor' {
  if (v.is_floor) return 'floor'
  return v.can_delete ? 'delete' : 'withdraw'
}

/** The releases a plan may be moved to: released, and not the one it sells. */
export function moveTargets(all: VersionInfo[], from: VersionInfo): VersionInfo[] {
  return all.filter((v) => v.state === 'released' && v.id !== from.id)
}

export const STATE_TONE: Record<VersionState, 'ok' | 'neutral' | 'danger'> = { released: 'ok', dev: 'neutral', withdrawn: 'danger' }
