// How long something lasted, in the largest whole unit.

import { n } from '../lib'

export function duration(seconds: number, t: (k: string, p?: Record<string, string>) => string): string {
  if (seconds >= 86_400) return t('{n} days', { n: n(Math.floor(seconds / 86_400)) })
  if (seconds >= 3600) return t('{n} hours', { n: n(Math.floor(seconds / 3600)) })
  return t('{n} minutes', { n: n(Math.floor(seconds / 60)) })
}
