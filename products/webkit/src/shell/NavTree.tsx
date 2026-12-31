import { useState } from 'react'
import { ChevronDown } from 'lucide-react'
import { useT } from '../i18n'
import { Link, n } from '../lib'
import type { ShellGroup, ShellItem } from './types'
import { AnimatePresence } from 'motion/react'
import { m } from '../components/motion'

// The sidebar and the drawer share this tree.

export function NavTree({ items, groups, onGo }: { items: ShellItem[]; groups: ShellGroup[]; onGo?: () => void }) {
  const { t } = useT()
  const [open, setOpen] = useState<Record<string, boolean>>({})
  const link = (i: ShellItem) => (
    <Link key={i.path} to={i.path} className={'sb-link' + (i.active ? ' active' : '')} aria-current={i.active ? 'page' : undefined} title={t(i.label)} aria-label={t(i.label)} onClick={onGo}>
      <i.icon aria-hidden />
      <span className="sb-text">{t(i.label)}</span>
      {!!i.badge && <span className="sb-pill">{n(i.badge)}</span>}
    </Link>
  )
  return (
    <>
      {items.filter((i) => !i.group).map(link)}
      {groups.map((g) => {
        const list = items.filter((i) => i.group === g.id)
        if (list.length === 0) return null
        const hasActive = list.some((i) => i.active)
        const isOpen = open[g.id] ?? (hasActive || (!items.some((i) => i.group && i.active) && g === groups[0]))
        return (
          <div key={g.id} className="sb-group">
            <button type="button" className={'sb-group-btn' + (hasActive ? ' has-active' : '')} title={t(g.label)} aria-label={t(g.label)} aria-expanded={isOpen} aria-controls={'sbg-' + g.id} onClick={() => setOpen((o) => ({ ...o, [g.id]: !isOpen }))}>
              <g.icon aria-hidden />
              <span className="sb-text">{t(g.label)}</span>
              {!isOpen && list.some((i) => i.badge) && <span className="sb-pill">{n(list.reduce((a, i) => a + (i.badge ?? 0), 0))}</span>}
              <ChevronDown className="sb-chev" size={15} aria-hidden />
            </button>
            <AnimatePresence initial={false}>
              {isOpen && (
                <m.div
                  key="children"
                  className="sb-children"
                  id={'sbg-' + g.id}
                  initial={{ opacity: 0, y: -4 }}
                  animate={{ opacity: 1, y: 0 }}
                  exit={{ opacity: 0, y: -4 }}
                >
                  {list.map(link)}
                </m.div>
              )}
            </AnimatePresence>
          </div>
        )
      })}
    </>
  )
}
