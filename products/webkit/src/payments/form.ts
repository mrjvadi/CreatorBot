// The method form: its draft, what is wrong in it and what is sent.
import { digits } from '../discount/money'
import type { Kind, Method, MethodBody } from './api'
import { parseAmount, showAmount } from './money'

export type Draft = {
  label: string
  note: string
  min: string
  max: string
  age: string
  auto: string
  /** Field values; a secret starts empty (empty keeps the stored one). */
  values: Record<string, string>
  clear: string[]
}

export function draftOf(kind: Kind, m: Method | undefined, currency: string): Draft {
  const values: Record<string, string> = {}
  for (const f of kind.fields) values[f.name] = f.secret ? '' : (m?.values[f.name] ?? '')
  return {
    label: m?.label ?? '',
    note: m?.note ?? '',
    min: showAmount(m?.min ?? 0, currency),
    max: showAmount(m?.max ?? 0, currency),
    age: m?.min_account_days ? String(m.min_account_days) : '',
    auto: m?.auto_approve_minutes ? String(m.auto_approve_minutes) : '',
    values,
    clear: [],
  }
}

export const MAX_AUTO_MINUTES = 7 * 24 * 60
const MAX_AGE_DAYS = 3650

export type Errors = Partial<Record<string, { key: string; params?: Record<string, number> }>>

/** `enabling` adds the rules that only matter while customers can use it. */
export function check(kind: Kind, m: Method | undefined, d: Draft, currency: string, enabling: boolean): Errors {
  const out: Errors = {}
  const min = parseAmount(d.min, currency)
  const max = parseAmount(d.max, currency)
  if (max > 0 && min > max) out.max = { key: 'Must not be less than the smallest amount.' }
  if (Number(d.age || 0) > MAX_AGE_DAYS) out.age = { key: 'At most {n} days.', params: { n: MAX_AGE_DAYS } }
  if (Number(d.auto || 0) > MAX_AUTO_MINUTES) out.auto = { key: 'At most {n} minutes (7 days).', params: { n: MAX_AUTO_MINUTES } }
  for (const f of kind.fields) {
    const v = d.values[f.name] ?? ''
    if (f.kind === 'number' && f.max > 0 && Number(v || 0) > f.max) out[f.name] = { key: 'At most {n}.', params: { n: f.max } }
    const stored = f.secret && !d.clear.includes(f.name) && (m?.secrets_set.includes(f.name) ?? false)
    if (enabling && f.required && !v.trim() && !stored) out[f.name] = { key: 'Needed to switch this method on.' }
  }
  return out
}

export function bodyOf(m: Method | undefined, d: Draft, currency: string, enabled: boolean): MethodBody {
  return {
    label: d.label.trim(),
    note: d.note.trim(),
    enabled,
    min: parseAmount(d.min, currency),
    max: parseAmount(d.max, currency),
    min_account_days: Number(digits(d.age) || 0),
    auto_approve_minutes: Number(digits(d.auto) || 0),
    values: Object.fromEntries(Object.entries(d.values).map(([k, v]) => [k, v.trim()])),
    clear: d.clear,
    version: m?.version ?? 0,
  }
}

/** The stored method unchanged but for its switch. */
export function toggled(m: Method | undefined, enabled: boolean): MethodBody {
  return {
    label: m?.label ?? '',
    note: m?.note ?? '',
    enabled,
    min: m?.min ?? 0,
    max: m?.max ?? 0,
    min_account_days: m?.min_account_days ?? 0,
    auto_approve_minutes: m?.auto_approve_minutes ?? 0,
    values: {},
    clear: [],
    version: m?.version ?? 0,
  }
}

/** A field the server sent no words for shows its name, not a catalogue key. */
export const worded = (text: string, fallback: string): string => (!text || text.startsWith('pay.') ? fallback : text)
