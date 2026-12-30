// The keyboard of a message of the texts editor, on the shared key grid.

import { Database, EyeOff, Lock, PowerOff, SquarePen, TriangleAlert } from 'lucide-react'
import { EmojiArt } from '../../emoji/EmojiArt'
import { useT } from '../../i18n'
import type { ScreenItem, View } from '../api'
import type { Drafts } from '../edit'
import { KeyGrid } from './KeyGrid'
import { DATA, isOwn, type Layout } from './layout'
import { buttonOf, colourOf, iconOf, labelOfItem, samples, switchedOff } from './model'
import type { useDrag } from './useDrag'

export { KEYBOARD_RTL } from './KeyGrid'

type Props = {
  view: View
  drafts: Drafts
  screen: ScreenItem
  layout: Layout
  max: number
  open: string
  broken: Set<string>
  drag: ReturnType<typeof useDrag>
  onOpen: (id: string) => void
  onLayout: (l: Layout) => void
}

export function Grid({ view, drafts, screen, layout, max, open, broken, drag, onOpen, onLayout }: Props) {
  const { t } = useT()
  const name = (id: string) => (id === DATA ? t('List from your data') : labelOfItem(view, drafts, id))
  const cell = (id: string) => {
    const fixed = !isOwn(id) && !!buttonOf(view, id)?.fixed
    const off = switchedOff(view, drafts, id)
    const hidden = !isOwn(id) && id !== DATA && !!buttonOf(view, id)?.hidden && !drafts['~layout.' + screen.id] && !screen.custom
    return {
      className: [colourOf(view, drafts, id), off && 'off', id === DATA && 'data', isOwn(id) && 'own', broken.has(id) && 'broken'],
      content: (
        <>
          {fixed && <Lock role="img" aria-label={t('Cannot be removed')} />}
          {off && <PowerOff role="img" aria-label={t('Not sent now')} />}
          {hidden && <EyeOff role="img" aria-label={t('Hidden')} />}
          {id === DATA && <Database aria-hidden />}
          {isOwn(id) && <SquarePen role="img" aria-label={t('Your button')} />}
          {broken.has(id) && <TriangleAlert role="img" aria-label={t('Needs attention')} />}
          {id !== DATA && iconOf(view, drafts, id) && <EmojiArt inline emoji={{ id: iconOf(view, drafts, id) }} />}
          <bdi>{id === DATA ? samples(screen)[0] ?? name(id) : name(id)}</bdi>
          {id === DATA && <small>{t('list')}</small>}
        </>
      ),
    }
  }
  return <KeyGrid layout={layout} max={max} open={open} empty={t('This message has no buttons.')} drag={drag} name={name} cell={cell} onOpen={onOpen} onLayout={onLayout} />
}
