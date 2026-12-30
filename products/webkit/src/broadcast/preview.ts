import type { Post } from './types'

type T = (k: string, p?: Record<string, string | number>) => string

/** What a post says, in one short piece of text. */
export function previewOf(p: Post, t: T): string {
  if (p.kind === 'code') return p.text || (p.code_slug ?? '')
  if (p.text === '') return t('Waiting for your message…')
  return p.text === '[رسانه]' ? t('[media message]') : p.text
}
