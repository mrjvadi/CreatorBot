import { api, type Instance, type PlatformMode } from '../api'
import { useLoad } from '../lib'

/**
 * How many platform buttons the bot carries right now: the ads service's
 * figure, which knows the platform-wide setting, and creator's own number when
 * ads is off, too old or not answering. null while it is being asked.
 */
export function usePlatformSeats(b: Instance, ads: boolean): number | null {
  const [res] = useLoad(() => (ads ? api.ads.instance(b.id) : Promise.resolve(null)), [b.id, ads])
  if (res.state === 'loading') return null
  const seen = res.state === 'ok' ? res.data : null
  return seen?.platform_buttons ? seen.platform_slots : b.platform_slots
}

/** The platform's buttons on a bot of a plan under mode; null when it cannot be told. */
export function planSeats(free: boolean, planSlots: number, mode: PlatformMode | '' | undefined): number | null {
  if (!mode) return null
  if (mode === 'off') return 0
  if (free) return planSlots
  return mode === 'all' ? Math.max(1, planSlots) : 0
}
