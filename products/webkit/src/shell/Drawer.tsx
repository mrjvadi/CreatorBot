import type { RefObject } from 'react'
import { ArrowRight, Languages, X } from 'lucide-react'
import { LANGS, useT } from '../i18n'
import { Brand } from './Brand'
import { NavTree } from './NavTree'
import type { ShellProps } from './types'

type Props = Pick<ShellProps, 'brand' | 'items' | 'groups'> & { dialogRef: RefObject<HTMLDialogElement | null>; needAttention: number }

/** Phone menu: the same navigation as the sidebar, in a native dialog. */
export function Drawer({ brand, items, groups, dialogRef, needAttention }: Props) {
  const { t, lang, setLang } = useT()
  const close = () => dialogRef.current?.close()
  return (
    <dialog ref={dialogRef} className="drawer" aria-label={t('Menu')} onClick={(e) => e.target === dialogRef.current && close()}>
      <div className="sidebar">
        <div className="sb-brand">
          <Brand brand={brand} />
          <button type="button" className="sb-collapse" onClick={close} aria-label={t('Close')}>
            <X size={16} aria-hidden />
          </button>
        </div>
        <nav className="sb-nav" aria-label={brand.name}>
          <NavTree items={items} groups={groups} onGo={close} />
        </nav>
        <div className="sb-foot">
          <a className="sb-link sb-platform" href="/#/bots">
            <ArrowRight className="flip-ltr" aria-hidden />
            <span className="sb-text">{t('All bots')}</span>
          </a>
          <div className="sb-link" style={{ justifyContent: 'space-between', cursor: 'default' }}>
            <span className="row" style={{ gap: 10 }}>
              <Languages aria-hidden /> <span className="sb-text">{t('Language')}</span>
            </span>
            <span className="seg" role="group" aria-label={t('Language')}>
              {LANGS.map((l) => (
                <button key={l.code} type="button" aria-pressed={lang === l.code} onClick={() => setLang(l.code)}>
                  {l.label}
                </button>
              ))}
            </span>
          </div>
          {needAttention > 0 && <span className="sr">{needAttention}</span>}
        </div>
      </div>
    </dialog>
  )
}
