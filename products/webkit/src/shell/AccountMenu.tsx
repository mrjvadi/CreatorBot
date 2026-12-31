import { useCallback, useRef, useState } from 'react'
import { ArrowRight, ChevronDown, Languages, Moon, Sun, User, X } from 'lucide-react'
import { LANGS, useT } from '../i18n'
import { useTheme } from '../ui'
import { useDismiss } from './dismiss'
import type { ShellAccount } from './types'
import { AnimatePresence } from 'motion/react'
import { m } from '../components/motion'
import { Separator } from '../components/ui/separator'

export function AccountMenu({ account, variant }: { account?: ShellAccount; variant: 'foot' | 'top' }) {
  const { t, lang, setLang } = useT()
  const [theme, toggle] = useTheme()
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  const close = useCallback(() => setOpen(false), [])
  useDismiss(open, close, ref)
  const who = account ? (account.owner ? t('Owner') : t('Admin')) : t('Account')
  return (
    <div className="pop-wrap" ref={ref}>
      {variant === 'foot' ? (
        <button type="button" className="sb-account" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)} title={who} aria-label={who}>
          <span className="avatar" aria-hidden>
            <User />
          </span>
          <span className="sb-account-text">
            <div className="sb-account-name">{who}</div>
            {account && <div className="sb-account-sub">{account.id}</div>}
          </span>
          <ChevronDown className="sb-chev" size={15} aria-hidden style={{ rotate: '180deg' }} />
        </button>
      ) : (
        <button type="button" className="tb-btn tb-avatar" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)} title={who} aria-label={who}>
          <span className="avatar" aria-hidden>
            <User />
          </span>
        </button>
      )}
      <AnimatePresence>
      {open && (
        <>
          <div className="pop-backdrop" onClick={close} />
          <m.div key="menu" className={'pop-panel' + (variant === 'foot' ? ' up' : '')} role="menu" initial={{ opacity: 0, y: variant === 'foot' ? 6 : -6, scale: 0.99 }} animate={{ opacity: 1, y: 0, scale: 1 }} exit={{ opacity: 0, y: variant === 'foot' ? 4 : -4, scale: 0.99 }}>
            <div className="pop-head">
              <div>
                <h2>{who}</h2>
                {account && <span className="muted small ltr">{account.id}</span>}
              </div>
              <button type="button" className="ghost icon pop-close desktop-hide" onClick={close} aria-label={t('Close')}>
                <X />
              </button>
            </div>
            <div className="menu-lang">
              <span className="row" style={{ gap: 8 }}>
                <Languages size={16} aria-hidden /> {t('Language')}
              </span>
              <span className="seg" role="group" aria-label={t('Language')}>
                {LANGS.map((l) => (
                  <button key={l.code} type="button" aria-pressed={lang === l.code} onClick={() => setLang(l.code)}>
                    {l.label}
                  </button>
                ))}
              </span>
            </div>
            <button type="button" className="menu-item" role="menuitem" onClick={toggle}>
              {theme === 'dark' ? <Sun /> : <Moon />} {theme === 'dark' ? t('Light mode') : t('Dark mode')}
            </button>
            <Separator className="menu-sep nil:bg-border" />
            <a className="menu-item" role="menuitem" href="/#/bots">
              <ArrowRight className="flip-ltr" /> {t('All bots')}
            </a>
          </m.div>
        </>
      )}
      </AnimatePresence>
    </div>
  )
}
