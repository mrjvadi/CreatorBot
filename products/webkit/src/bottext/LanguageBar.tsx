// Which bot language is shown and edited.

import { useState } from 'react'
import { useT } from '../i18n'
import { n } from '../lib/format'
import { Confirm } from '../ui/dialog'
import type { View } from './api'

export function LanguageBar({ view, dirty, onLang }: { view: View; dirty: boolean; onLang: (code: string) => void }) {
  const { t } = useT()
  const [asked, setAsked] = useState('')
  const languages = view.languages ?? []
  if (languages.length < 2) return null
  const name = (code: string) => languages.find((l) => l.code === code)?.name ?? code
  const choose = (code: string) => (dirty ? setAsked(code) : onLang(code))
  return (
    <div className="bt-lang">
      <div className="seg" role="group" aria-label={t('Language of the texts')}>
        {languages.map((l) => (
          <button key={l.code} type="button" lang={l.code} aria-pressed={l.code === view.lang} title={l.code === view.bot_lang ? t('The bot speaks this language') : undefined} onClick={() => l.code !== view.lang && choose(l.code)}>
            {l.name}
            {l.code === view.bot_lang && <span className="bt-lang-own" aria-hidden />}
          </button>
        ))}
      </div>
      {view.lang !== view.bot_lang && <p className="hint">{t('The bot speaks {name}; here you prepare another language.', { name: name(view.bot_lang) })}</p>}
      {Object.entries(view.elsewhere ?? {}).map(([code, count]) => (
        <p key={code} className="hint">{t('Texts you changed only in {name}: {count}. Here they have the default wording.', { count: n(count), name: name(code) })}</p>
      ))}
      <Confirm
        open={asked !== ''}
        title={t('Leave without saving?')}
        body={t('The changes you have not saved will be lost.')}
        confirmLabel={t('Discard and switch')}
        onClose={() => setAsked('')}
        onConfirm={() => onLang(asked)}
      />
    </div>
  )
}
