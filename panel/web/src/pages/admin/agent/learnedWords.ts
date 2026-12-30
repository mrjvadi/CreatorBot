import type { Learned } from '../../../agentLearnedApi'

export const CLASS_NAMES: Record<string, string> = { talk: 'Small talk', live: 'Changes often' }
export const ANSWER_MOST = 220
export const MOST_ANSWERS = 40

// The keys the service looks up by; two of them are marks and are put in words.
export function wordingOf(e: Learned, t: (key: string) => string): string {
  const words = e.phrases.slice(0, 3).map((p) => (p === '«name»' ? t('Just its name') : p.startsWith('«sticker»') ? t('A sticker') : p))
  return words.join('، ') || e.intent
}
