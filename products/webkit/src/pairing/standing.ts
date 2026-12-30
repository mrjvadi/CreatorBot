// A paired bot's standing in plain words. Pure; the results are dictionary keys.
import type { Pair } from './types'

export type LinkTone = 'ok' | 'warn' | 'off' | 'idle'
export type LinkStanding = { tone: LinkTone; label: string }

/** `last_error` is a short machine word from the bus. */
export function linkProblem(code: string): string {
  switch (code) {
    case 'no_answer':
      return 'The other bot did not answer.'
    case 'bad_reply':
      return 'The other bot’s answer could not be verified. Its key may be out of date.'
    case 'rate_limited':
      return 'The other bot asked this one to slow down.'
    default:
      return 'The last exchange with the other bot failed.'
  }
}

export function linkStanding(p: Pair | null): LinkStanding {
  if (!p) return { tone: 'idle', label: 'Not connected' }
  if (p.rotating) return { tone: 'warn', label: 'New key not confirmed yet' }
  if (!p.connected) return { tone: 'warn', label: 'Not connected yet' }
  if (p.last_error) return { tone: 'warn', label: 'Connected, with a problem' }
  return { tone: 'ok', label: 'Connected' }
}
