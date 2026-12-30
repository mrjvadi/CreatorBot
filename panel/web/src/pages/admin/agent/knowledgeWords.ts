import type { Verdict } from '../../../agentKnowledgeApi'
import type { Tone } from '../../../ui'

export const KIND_LABELS: Record<string, string> = {
  fact: 'Fact',
  person: 'Public figure',
  place: 'Place',
  company: 'Company',
  product: 'Product',
  software: 'Software',
  howto: 'How-to',
  event: 'Event',
  sport: 'Sport',
  law: 'Law',
  health: 'Health',
  definition: 'Definition',
  claim: 'Claim',
  news: 'News',
  weather: 'Weather',
  schedule: 'Schedule',
}

export const VERDICTS: Record<Exclude<Verdict, ''>, { label: string; tone: Tone }> & Record<string, { label: string; tone: Tone }> = {
  true: { label: 'True', tone: 'ok' },
  false: { label: 'False', tone: 'danger' },
  partly: { label: 'Partly true', tone: 'warn' },
  unproven: { label: 'Unproven', tone: 'neutral' },
  not_yet: { label: 'Not happened yet', tone: 'info' },
  opinion: { label: 'Opinion', tone: 'neutral' },
}

// The service answers 502 with a code; the reader gets what failed.
export function refreshFailure(code: string): string {
  if (code.startsWith('model_')) return 'The model could not be reached. Try again later.'
  if (code.startsWith('search_')) return 'The search did not answer. Try again later.'
  return code
}
