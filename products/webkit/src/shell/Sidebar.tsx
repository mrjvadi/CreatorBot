import { ArrowRight, PanelLeftClose } from 'lucide-react'
import { useT } from '../i18n'
import { AccountMenu } from './AccountMenu'
import { Brand } from './Brand'
import { NavTree } from './NavTree'
import type { ShellProps } from './types'

type Props = Pick<ShellProps, 'brand' | 'items' | 'groups' | 'account'> & { rail: boolean; onToggleRail: () => void }

/** The desktop navy sidebar (a 72px icon rail when collapsed). */
export function Sidebar({ brand, items, groups, account, rail, onToggleRail }: Props) {
  const { t } = useT()
  return (
    <aside className="sidebar" aria-label={brand.name}>
      <div className="sb-brand">
        <Brand brand={brand} />
        <button type="button" className="sb-collapse" onClick={onToggleRail} aria-label={rail ? t('Expand menu') : t('Collapse menu')} title={rail ? t('Expand menu') : t('Collapse menu')} aria-pressed={rail}>
          <PanelLeftClose size={16} aria-hidden />
        </button>
      </div>
      <nav className="sb-nav" aria-label={brand.name}>
        <NavTree items={items} groups={groups} />
      </nav>
      <div className="sb-foot">
        <a className="sb-link sb-platform" href="/#/bots" title={t('All bots')} aria-label={t('All bots')}>
          <ArrowRight className="flip-ltr" aria-hidden />
          <span className="sb-text">{t('All bots')}</span>
        </a>
        <AccountMenu account={account} variant="foot" />
      </div>
    </aside>
  )
}
