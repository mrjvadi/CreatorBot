import { MoreHorizontal } from 'lucide-react'
import { useT } from '../i18n'
import { Link } from '../lib'
import type { ShellItem } from './types'
import { m } from '../components/motion'

/** Phone bottom tabs: up to four pages and "More", which opens the drawer. */
export function Tabbar({ items, label, onMore }: { items: ShellItem[]; label: string; onMore: () => void }) {
  const { t } = useT()
  const phoneItems = items.filter((i) => i.phone).slice(0, 4)
  const moreActive = items.some((i) => !i.phone && i.active) || !phoneItems.some((i) => i.active)
  return (
    <nav className="tabbar" aria-label={label}>
      {phoneItems.map((i) => (
        <Link key={i.path} to={i.path} className={'tab' + (i.active ? ' active' : '')} aria-current={i.active ? 'page' : undefined}>
          <span className="tab-ico">
            {i.active && <m.span layoutId="tabbar-active" className="tab-pill" aria-hidden />}
            <i.icon aria-hidden />
          </span>
          {t(i.label)}
        </Link>
      ))}
      <button type="button" className={'tab' + (moreActive ? ' active' : '')} aria-haspopup="dialog" onClick={onMore}>
        <span className="tab-ico">
          {moreActive && <m.span layoutId="tabbar-active" className="tab-pill" aria-hidden />}
          <MoreHorizontal aria-hidden />
        </span>
        {t('More')}
      </button>
    </nav>
  )
}
