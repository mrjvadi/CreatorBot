// What the forms decide before the service does.
import type { AgentSettings } from '../../../agentApi'

export const CHARACTER_MAX = 2000

export type FieldErrors = Record<string, string>

export const toLatin = (s: string) => s.replace(/[۰-۹]/g, (d) => String('۰۱۲۳۴۵۶۷۸۹'.indexOf(d))).replace(/[٠-٩]/g, (d) => String('٠١٢٣٤٥٦٧٨٩'.indexOf(d)))

// wholeNumber is NaN for anything but digits, so a half-typed field is never
// saved as 0.
export function wholeNumber(text: string): number {
  const s = toLatin(text.trim())
  return /^[0-9]{1,9}$/.test(s) ? Number(s) : NaN
}

export function telegramID(text: string): number | null {
  const s = toLatin(text.trim())
  return /^[1-9][0-9]{0,15}$/.test(s) && Number.isSafeInteger(Number(s)) ? Number(s) : null
}

// Characters, not UTF-16 units: an emoji counts once, as the service counts it.
export const characters = (s: string) => [...s].length

// problems are keys of the dictionary, by the field's last name.
export function problems(s: AgentSettings): FieldErrors {
  const out: FieldErrors = {}
  if (!s.persona.name.trim()) out.name = 'Write a name.'
  if (characters(s.persona.character) > CHARACTER_MAX) out.character = 'The character text can be up to {max} characters.'
  if (!(s.limits.max_steps >= 1)) out.max_steps = 'Enter a whole number, 1 or more.'
  if (!(s.limits.history_days >= 1)) out.history_days = 'Enter a whole number, 1 or more.'
  if (!(s.access.daily_limit >= 0)) out.daily_limit = 'Enter a whole number; 0 means no limit.'
  const fiveHours = s.access.five_hour_limit ?? 0
  if (!(Number.isInteger(fiveHours) && fiveHours >= 0 && fiveHours <= 100_000)) out.five_hour_limit = 'Enter a number from 0 to 100000; 0 means no limit.'
  const all = s.groups.daily_limit ?? 0
  if (!(all >= 0 && all <= 100_000)) out.groups_daily_limit = 'Enter a number from 0 to 100000; 0 means no limit.'
  const calls = s.knowledge?.daily_refresh_calls ?? 0
  if (!(calls >= 0 && calls <= 2000)) out.daily_refresh_calls = 'Enter a number from 0 to 2000.'
  const learning = s.limits.daily_learning ?? 0
  if (!(learning >= 0 && learning <= 5000)) out.daily_learning = 'Enter a number from 0 to 5000.'
  return { ...out, ...downloadProblems(s) }
}

function downloadProblems({ downloads: d }: AgentSettings): FieldErrors {
  const out: FieldErrors = {}
  if (!d) return out
  if (!(d.max_mb >= 1 && d.max_mb <= 500)) out.max_mb = 'Enter a number from 1 to 500.'
  if (!(d.guest_max_mb >= 1 && d.guest_max_mb <= d.max_mb)) out.guest_max_mb = 'Enter a number from 1 up to the largest file.'
  if (!(d.daily_limit >= 0 && d.daily_limit <= 1000)) out.downloads_daily_limit = 'Enter a number from 0 to 1000; 0 means no limit.'
  if (!(d.link_days >= 1 && d.link_days <= 365)) out.link_days = 'Enter a number from 1 to 365.'
  return out
}

// The service names a field by its path ("persona.name"); the forms by its end.
// Access, groups and downloads each have a daily_limit, so two keep their owner.
const OWN_NAME: Record<string, string> = { 'groups.daily_limit': 'groups_daily_limit', 'downloads.daily_limit': 'downloads_daily_limit' }
export const lastName = (field: string) => OWN_NAME[field] ?? field.slice(field.lastIndexOf('.') + 1)

// A source comes from a web page, so only a web address becomes a link.
export const webAddress = (url: string) => (/^https?:\/\//i.test(url) ? url : null)

export const TOOL_NAMES: Record<string, string> = {
  web_search: 'Search the web',
  open_page: 'Read a page',
  screenshot: 'Screenshot',
  remember: 'Remember',
  forget: 'Forget',
  list_memories: 'List memories',
  set_reminder: 'Set a reminder',
  list_reminders: 'List reminders',
  cancel_reminder: 'Cancel a reminder',
  calculate: 'Calculate',
  read_file: 'Read a file',
  market_price: 'Market prices',
}

export const OUTCOMES = {
  ok: { label: 'Answered', tone: 'ok' },
  failed: { label: 'Failed', tone: 'danger' },
  stopped: { label: 'Stopped by the person', tone: 'neutral' },
  limited: { label: 'Limit reached', tone: 'warn' },
} as const
