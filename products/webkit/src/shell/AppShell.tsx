// The product shell: navy sidebar (collapsible to a rail), top bar, command
// palette, alert centre, phone tabs and drawer. Each app's App.tsx passes its
// own brand, pages, alerts and searchable records.

import { useCallback, useEffect, useRef, useState } from 'react'
import { ArrowRight, Languages, Moon, Sun } from 'lucide-react'
import { LANGS, useT } from '../i18n'
import { useRoute } from '../lib'
import { useTheme } from '../ui'
import { Drawer } from './Drawer'
import { Palette } from './Palette'
import { Sidebar } from './Sidebar'
import { Tabbar } from './Tabbar'
import { Topbar } from './Topbar'
import type { PaletteAction, ShellProps } from './types'
import { PageMotion } from '../components/motion'
import { useRail, useRecent, useScrolled, useSearchHotkey } from './useShellState'

export function AppShell({ brand, storageKey, items, groups, account, alerts, loadRecords, actions = [], children }: ShellProps) {
  const { t, lang, setLang } = useT()
  const nextLang = LANGS[(LANGS.findIndex((l) => l.code === lang) + 1) % LANGS.length]!
  const route = useRoute()
  const [theme, toggleTheme] = useTheme()
  const drawer = useRef<HTMLDialogElement>(null)
  const [rail, toggleRail] = useRail(storageKey)
  const [recent, remember] = useRecent(storageKey)
  const scrolled = useScrolled()
  const [pal, setPal] = useState(false)
  const openPalette = useCallback(() => setPal(true), [])
  useSearchHotkey(openPalette)
  useEffect(() => {
    drawer.current?.close()
    const hit = items.find((i) => i.path === route)
    if (hit && route !== '/') remember(route)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [route])
  const paletteActions: PaletteAction[] = [
    ...actions,
    { id: 'theme', label: theme === 'dark' ? t('Switch to light mode') : t('Switch to dark mode'), icon: theme === 'dark' ? Sun : Moon, run: toggleTheme },
    { id: 'lang', label: nextLang.label, icon: Languages, run: () => setLang(nextLang.code) },
    { id: 'bots', label: t('All bots'), icon: ArrowRight, run: () => (window.location.href = '/#/bots') },
  ]
  const openDrawer = () => drawer.current?.showModal()

  return (
    <div className={'shell' + (rail ? ' rail' : '')}>
      <Sidebar brand={brand} items={items} groups={groups} account={account} rail={rail} onToggleRail={toggleRail} />
      <div className="shell-main">
        <Topbar brand={brand} account={account} alerts={alerts} scrolled={scrolled} onMenu={openDrawer} onSearch={openPalette} />
        <main className="content" id="main">
          <PageMotion route={route}>{children}</PageMotion>
        </main>
      </div>
      <Tabbar items={items} label={brand.name} onMore={openDrawer} />
      <Drawer brand={brand} items={items} groups={groups} dialogRef={drawer} needAttention={alerts.filter((a) => a.tone !== 'info').length} />
      <Palette open={pal} onClose={() => setPal(false)} items={items} actions={paletteActions} loadRecords={loadRecords} recent={recent} remember={remember} />
    </div>
  )
}
