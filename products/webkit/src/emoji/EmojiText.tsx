// A message or caption as Telegram sends it: the plain text, with the custom
// emoji at their places drawn. Offsets are UTF-16 units, as JavaScript counts.

import type { ReactNode } from 'react'
import { EmojiArt } from './EmojiArt'

export type EmojiSpan = { offset: number; length: number; id: string }

export function EmojiText({ text, spans }: { text: string; spans?: EmojiSpan[] }) {
  const out: ReactNode[] = []
  let at = 0
  for (const s of [...(spans ?? [])].sort((a, b) => a.offset - b.offset)) {
    const end = s.offset + s.length
    if (s.offset < at || s.length <= 0 || end > text.length) continue
    out.push(text.slice(at, s.offset), <EmojiArt key={s.offset} inline emoji={{ id: s.id, alt: text.slice(s.offset, end) }} />)
    at = end
  }
  out.push(text.slice(at))
  return <>{out}</>
}
