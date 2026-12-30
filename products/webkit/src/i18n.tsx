// i18n: the key is the English sentence; a dictionary maps it per language.
// A missing translation falls back to the key, so a new string never shows
// as a blank — it shows in English until translated. Persian is the default
// for this platform; the choice is remembered per browser and also flips
// the document's direction.
//
// A language is files only: i18n/lang/<code>.json (the same facts as
// products/kit/lang/locales, which a Go test compares) and its dictionaries in
// i18n/<code>/*.ts. Persian's dictionaries are i18n/*.ts, in the kit and in an
// app's src/i18n/.

import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'

export type Lang = string

export type LangMeta = {
  code: Lang
  label: string
  dir: 'rtl' | 'ltr'
  locale: string
  calendar: 'persian' | 'gregorian'
  /** Intl numbering system, where the locale's default is not enough. */
  numbering?: string
}

type MetaFile = Omit<LangMeta, 'label' | 'dir' | 'calendar'> & { name: string; dir: string; calendar: string }

const RANK: Record<string, number> = { fa: 0, en: 1 }
const metaFiles = import.meta.glob<MetaFile>('./i18n/lang/*.json', { eager: true, import: 'default' })
export const LANGS: LangMeta[] = Object.values(metaFiles)
  .map(({ name, dir, calendar, ...m }): LangMeta => ({ ...m, label: name, dir: dir === 'ltr' ? 'ltr' : 'rtl', calendar: calendar === 'persian' ? 'persian' : 'gregorian' }))
  .sort((a, b) => (RANK[a.code] ?? 2) - (RANK[b.code] ?? 2) || a.code.localeCompare(b.code))

/** The facts of a language; Persian's for one the panel does not know. */
export function langMeta(code: Lang): LangMeta {
  return LANGS.find((l) => l.code === code) ?? LANGS[0]!
}

const KEY = 'panel.lang'
const known = (v: string | null | undefined): v is Lang => LANGS.some((l) => l.code === v)

function stored(): Lang | null {
  try {
    const v = localStorage.getItem(KEY)
    return known(v) ? v : null
  } catch {
    return null /* private mode */
  }
}

function readLang(): Lang {
  const browser = navigator.language.toLowerCase().split('-')[0]
  return stored() ?? (known(browser) ? browser : 'fa')
}

// The current locale, readable outside React (formatting helpers).
export let currentLocale = 'fa-IR'
export let currentLang: Lang = 'fa'

type Ctx = { lang: Lang; setLang: (l: Lang) => void; /** The first value (the bot's language): used only while nobody chose. */ suggestLang: (l: Lang) => void; t: (key: string, params?: Record<string, string | number>) => string }
const I18nCtx = createContext<Ctx>({ lang: 'fa', setLang: () => {}, suggestLang: () => {}, t: (k) => k })

export function I18nProvider({ children }: { children: ReactNode }) {
  const [lang, setLangState] = useState<Lang>(readLang)
  useEffect(() => {
    const meta = langMeta(lang)
    document.documentElement.lang = lang
    document.documentElement.dir = meta.dir
    currentLocale = meta.locale
    currentLang = lang
  }, [lang])
  const setLang = useCallback((l: Lang) => {
    try {
      localStorage.setItem(KEY, l)
    } catch {
      /* ignore */
    }
    setLangState(l)
  }, [])
  const suggestLang = useCallback((l: Lang) => {
    if (known(l) && !stored()) setLangState(l)
  }, [])
  const t = useCallback(
    (key: string, params?: Record<string, string | number>) => {
      let s: string = lang === 'en' ? key : (dictionaries[lang]?.[key] ?? key)
      if (params) for (const [k, v] of Object.entries(params)) s = s.replaceAll(`{${k}}`, String(v))
      return s
    },
    [lang],
  )
  const value = useMemo(() => ({ lang, setLang, suggestLang, t }), [lang, setLang, suggestLang, t])
  return <I18nCtx.Provider value={value}>{children}</I18nCtx.Provider>
}

// hasTranslation: whether a Persian sentence exists for this key.
export function hasTranslation(key: string): boolean {
  return key in (dictionaries.fa ?? {})
}

export function useT() {
  return useContext(I18nCtx)
}

export function LangSwitch() {
  const { lang, setLang } = useT()
  return (
    <select className="lang" value={lang} onChange={(e) => setLang(e.target.value)} aria-label="Language">
      {LANGS.map((l) => (
        <option key={l.code} value={l.code}>
          {l.label}
        </option>
      ))}
    </select>
  )
}

// ── Dictionaries ───────────────────────────────────────────────────────────
//
// Every file of a language, the kit's and the app's, merged. Each
// default-exports a Record<string, string> keyed by the English sentence. (The
// app path is absolute from the app root, the kit's is relative.)
const persian = import.meta.glob<Record<string, string>>(['./i18n/*.ts', '/src/i18n/*.ts'], { eager: true, import: 'default' })
const others = import.meta.glob<Record<string, string>>(['./i18n/*/*.ts', '/src/i18n/*/*.ts'], { eager: true, import: 'default' })
const dictionaries: Record<Lang, Record<string, string>> = {}

function merge(code: Lang, file: string, dict: Record<string, string>) {
  const into = (dictionaries[code] ??= {})
  for (const [k, v] of Object.entries(dict)) {
    if (import.meta.env.DEV && k in into && into[k] !== v) console.warn(`i18n: "${k}" is defined twice (again in ${file})`)
    into[k] = v
  }
}
for (const [file, dict] of Object.entries(persian)) merge('fa', file, dict)
for (const [file, dict] of Object.entries(others)) merge(file.split('/').at(-2)!, file, dict)
