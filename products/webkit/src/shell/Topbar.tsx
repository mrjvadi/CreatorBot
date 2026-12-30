import { Menu, Moon, Search, Sun } from 'lucide-react'
import { useT } from '../i18n'
import { useTheme } from '../ui'
import { AccountMenu } from './AccountMenu'
import { AlertCentre } from './AlertCentre'
import type { ShellProps } from './types'

type Props = Pick<ShellProps, 'brand' | 'account' | 'alerts'> & { scrolled: boolean; onMenu: () => void; onSearch: () => void }

/** Top bar: menu (phone), brand (phone), search, alerts, theme, account. */
export function Topbar({ brand, account, alerts, scrolled, onMenu, onSearch }: Props) {
  const { t } = useT()
  const [theme, toggleTheme] = useTheme()
  return (
    <header className={'topbar' + (scrolled ? ' scrolled' : '')}>
      <button type="button" className="tb-btn tb-menu" onClick={onMenu} aria-label={t('Menu')} aria-haspopup="dialog" title={t('Menu')}>
        <Menu />
      </button>
      <div className="tb-brand">
        <span className="brand-mark">
          <brand.icon aria-hidden />
        </span>
        <span className="name">{brand.sub ?? brand.name}</span>
      </div>
      <button type="button" className="search-btn" onClick={onSearch} aria-haspopup="dialog">
        <Search aria-hidden />
        <span className="grow">{t('Search pages, actions and records…')}</span>
        <kbd>Ctrl K</kbd>
      </button>
      <span className="tb-spacer" />
      <button type="button" className="tb-btn tb-search" onClick={onSearch} aria-label={t('Search')} title={t('Search')}>
        <Search />
      </button>
      <AlertCentre alerts={alerts} />
      <button type="button" className="tb-btn desktop-only" onClick={toggleTheme} aria-label={theme === 'dark' ? t('Light mode') : t('Dark mode')} title={theme === 'dark' ? t('Light mode') : t('Dark mode')}>
        {theme === 'dark' ? <Sun /> : <Moon />}
      </button>
      <AccountMenu account={account} variant="top" />
    </header>
  )
}
