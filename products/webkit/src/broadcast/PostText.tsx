import { useT } from '@kit/i18n'
import { toEntities } from '../bottext/rich/entities'
import { EmojiText, type EmojiSpan } from '../emoji/EmojiText'
import { previewOf } from './preview'
import type { Post } from './types'

/** An HTML message that carries custom emoji, as its words with the emoji drawn; null for any other. */
export function withEmoji(html: string): { text: string; spans: EmojiSpan[] } | null {
  if (!html.includes('<tg-emoji ')) return null
  const { text, entities } = toEntities(html)
  const spans = entities.flatMap((e) => (e.custom_emoji_id ? [{ offset: e.offset, length: e.length, id: e.custom_emoji_id }] : []))
  return spans.length ? { text, spans } : null
}

export function PostText({ post }: { post: Post }) {
  const { t } = useT()
  const drawn = post.kind === 'text' && post.parse_html ? withEmoji(post.text) : null
  return drawn ? <EmojiText {...drawn} /> : <>{previewOf(post, t)}</>
}
