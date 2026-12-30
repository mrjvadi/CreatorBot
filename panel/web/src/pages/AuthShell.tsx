import nilLogo from "../nil.svg?inline"
import type { ReactNode } from 'react'
import { Wallet, Bot as BotIcon, Activity } from 'lucide-react'
import { LangSwitch, useT } from '../i18n'
import { ThemeToggle } from '../ui'

// The frame of the sign-in pages (/login, /enter): a navy brand side with
// three short benefits and a clean card on the other side. On a phone the
// brand side shrinks to a slim band and the card comes first in reach.
export function AuthShell({ children }: { children: ReactNode }) {
  const { t } = useT()
  const benefits = [
    { icon: BotIcon, text: t('Rent a ready bot and have it running in minutes.') },
    { icon: Wallet, text: t('Pay from one TON wallet; every charge is recorded.') },
    { icon: Activity, text: t('Follow every bot, its term and its health in one place.') },
  ]
  return (
    <div className="auth">
      <aside className="auth-brand">
        <div className="auth-brand-in">
          <span className="brand-mark" aria-hidden>
            <img src={nilLogo} alt="" width="36" height="36" />
          </span>
          <h1>{t('Nil Platform')}</h1>
          <p className="auth-lead">{t('Rent and manage Telegram bots in a few minutes.')}</p>
          <ul className="auth-benefits">
            {benefits.map(({ icon: Icon, text }) => (
              <li key={text}>
                <span className="auth-ico"><Icon size={18} aria-hidden /></span>
                <span>{text}</span>
              </li>
            ))}
          </ul>
        </div>
      </aside>
      <main className="auth-side" id="main">
        <div className="auth-corner">
          <LangSwitch />
          <ThemeToggle />
        </div>
        <div className="auth-card">{children}</div>
      </main>
    </div>
  )
}
