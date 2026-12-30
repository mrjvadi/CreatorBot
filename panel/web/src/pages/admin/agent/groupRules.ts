// What the group forms decide before the service does (bounds of API-2.md).
import type { Group, GroupSettings } from '../../../agentGroupsApi'
import { characters, toLatin, type FieldErrors } from './rules'

export const GROUP_CHARACTER_MAX = 1000
export const RULES_MAX = 2000
const LIMIT_MAX = 10_000

// A word list typed with commas or lines.
export const wordList = (text: string) => [...new Set(text.split(/[,،\n]+/).map((w) => w.trim().replace(/\s+/g, ' ')).filter(Boolean))]

// null while a line is not a group id.
export function chatIDs(text: string): number[] | null {
  const parts = toLatin(text).split(/[\s,،]+/).filter(Boolean)
  return parts.every((p) => /^-[1-9][0-9]{0,15}$/.test(p)) ? parts.map(Number) : null
}

export function matches(g: Group, query: string): boolean {
  const want = toLatin(query.trim()).toLowerCase().replace(/^@/, '')
  return `${g.title} ${g.username} ${g.id}`.toLowerCase().includes(want)
}

const limit = (v: number) => v >= 0 && v <= LIMIT_MAX
const alias = (a: string) => characters(a) >= 2 && characters(a) <= 20 && /^[\p{L}\p{N}‌]+$/u.test(a)

// Problems by the field's last name; the values are keys of the dictionary.
export function groupProblems(s: GroupSettings): FieldErrors {
  const out: FieldErrors = {}
  if (characters(s.character) > GROUP_CHARACTER_MAX) out.character = 'At most 1000 characters.'
  if (characters(s.rules) > RULES_MAX) out.rules = 'At most 2000 characters.'
  if (s.aliases.length > 5 || !s.aliases.every(alias)) out.aliases = 'At most 5 single words, each of 2 to 20 letters.'
  if (s.topics.length > 10 || s.topics.some((x) => characters(x) > 40)) out.topics = 'At most 10 topics, each up to 40 characters.'
  if (!limit(s.daily_limit)) out.daily_limit = 'Enter a number from 0 to 10000; 0 means no limit.'
  if (!limit(s.person_daily_limit)) out.person_daily_limit = 'Enter a number from 0 to 10000; 0 means no limit.'
  return out
}

