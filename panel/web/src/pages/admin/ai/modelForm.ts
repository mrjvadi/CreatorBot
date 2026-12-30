import type { AIModel } from '../../../aiApi'
import { formatScaled, NANO_DIGITS, parseScaled } from '../../../aiUnits'

export type ModelForm = {
  alias: string
  upstream: string
  model: string
  input: string
  output: string
  max: string
  fallbackUpstream: string
  fallbackModel: string
  enabled: boolean
}
export type ModelErrors = Partial<Record<keyof ModelForm, string>>

// Bounds of the contract (platform-contracts/ai/v1).
const MAX_PRICE = 10_000_000_000_000
const MIN_OUTPUT = 16
const MAX_OUTPUT = 32_000

export const toModelForm = (m: AIModel | null): ModelForm => ({
  alias: m?.alias ?? '',
  upstream: m?.upstream ?? '',
  model: m?.model ?? '',
  input: m ? formatScaled(m.input_nano_usd_per_mtok, NANO_DIGITS) : '',
  output: m ? formatScaled(m.output_nano_usd_per_mtok, NANO_DIGITS) : '',
  max: String(m?.max_output_tokens ?? 1000),
  fallbackUpstream: m?.fallback_upstream ?? '',
  fallbackModel: m?.fallback_model ?? '',
  enabled: m?.enabled ?? true,
})

const price = (s: string): number | null => {
  const v = parseScaled(s, NANO_DIGITS)
  return v !== null && v > 0 && v <= MAX_PRICE ? v : null
}

export function readModel(f: ModelForm, taken: string[]): { model: AIModel } | { errors: ModelErrors } {
  const errors: ModelErrors = {}
  const alias = f.alias.trim()
  const input = price(f.input)
  const output = price(f.output)
  const max = parseScaled(f.max, 0)
  if (!alias || alias.length > 64) errors.alias = 'Give the model a short name (64 characters at most).'
  else if (taken.includes(alias)) errors.alias = 'There is already a model with this name.'
  if (!f.upstream.trim()) errors.upstream = 'This field is required.'
  if (!f.model.trim()) errors.model = 'This field is required.'
  if (input === null) errors.input = 'Enter a price above zero, in dollars.'
  if (output === null) errors.output = 'Enter a price above zero, in dollars.'
  if (max === null || max < MIN_OUTPUT || max > MAX_OUTPUT) errors.max = 'Enter a number from 16 to 32000.'
  const fu = f.fallbackUpstream.trim()
  const fm = f.fallbackModel.trim()
  if (!fu !== !fm) errors[fu ? 'fallbackModel' : 'fallbackUpstream'] = 'Fill both fallback fields, or neither.'
  if (Object.keys(errors).length) return { errors }
  return {
    model: {
      alias,
      upstream: f.upstream.trim(),
      model: f.model.trim(),
      fallback_upstream: fu || undefined,
      fallback_model: fm || undefined,
      input_nano_usd_per_mtok: input!,
      output_nano_usd_per_mtok: output!,
      max_output_tokens: max!,
      enabled: f.enabled,
    },
  }
}
