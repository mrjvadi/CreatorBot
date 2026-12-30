// Theme: defaults to the OS preference; a toggle overrides it and is remembered
// per browser. Both palettes are hand-picked token sets, not an inversion.

import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react'
import { Moon, Sun } from 'lucide-react'
import { useT } from '../i18n'

type Theme = 'light' | 'dark'
const THEME_KEY = 'panel.theme'

function readTheme(): Theme {
  try {
    const saved = localStorage.getItem(THEME_KEY)
    if (saved === 'light' || saved === 'dark') return saved
  } catch {
    /* private mode */
  }
  return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
}

const ThemeCtx = createContext<[Theme, () => void]>(['light', () => {}])

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [theme, setTheme] = useState<Theme>(readTheme)
  useEffect(() => {
    document.documentElement.dataset.theme = theme
  }, [theme])
  const toggle = useCallback(() => {
    setTheme((t) => {
      const next = t === 'dark' ? 'light' : 'dark'
      try {
        localStorage.setItem(THEME_KEY, next)
      } catch {
        /* ignore */
      }
      return next
    })
  }, [])
  return <ThemeCtx.Provider value={[theme, toggle]}>{children}</ThemeCtx.Provider>
}

export function useTheme() {
  return useContext(ThemeCtx)
}

export function ThemeToggle({ className = 'ghost icon' }: { className?: string }) {
  const { t } = useT()
  const [theme, toggle] = useContext(ThemeCtx)
  const Icon = theme === 'dark' ? Sun : Moon
  const label = theme === 'dark' ? t('Light mode') : t('Dark mode')
  return (
    <button type="button" className={className} onClick={toggle} title={label} aria-label={label}>
      <Icon />
    </button>
  )
}
