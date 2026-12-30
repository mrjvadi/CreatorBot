// One custom emoji as a picture (art.ts draws it).

import { useEffect, useRef } from 'react'
import { mountEmoji, type Art } from './art'
import './emoji.css'

type Props = {
  emoji: Art
  /** In a line of text, at its size. */
  inline?: boolean
}

export function EmojiArt({ emoji, inline }: Props) {
  const ref = useRef<HTMLSpanElement>(null)
  const { id, alt, kind, repaint } = emoji
  useEffect(() => (ref.current ? mountEmoji(ref.current, { id, alt, kind, repaint }) : undefined), [id, alt, kind, repaint])
  // Without a plain emoji of its own it only decorates a label.
  const named = inline && alt
  return <span ref={ref} className={'em-art' + (inline ? ' inline' : '')} role={named ? 'img' : undefined} aria-label={named ? alt : undefined} aria-hidden={named ? undefined : true} />
}
