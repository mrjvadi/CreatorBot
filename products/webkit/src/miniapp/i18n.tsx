// Sentences by key, one JSON file per language. The app's check script proves
// every language has the same keys and placeholders.

import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'
import { langMeta } from './langs'

export type Params = Record<string, string | number>
export type Translate<K extends string> = (key: K, params?: Params) => string

export function createI18n<K extends string>(dictionaries: Record<string, Record<K, string>>, fallback = 'fa') {
  type Ctx = { lang: string; t: Translate<K>; setLang: (code: string) => void }
  const Context = createContext<Ctx | null>(null)
  const pick = (code: string) => (code.split('-')[0]! in dictionaries ? code.split('-')[0]! : fallback)

  function Provider({ initial, children }: { initial: string; children: ReactNode }) {
    const [lang, setLang] = useState(() => pick(initial))
    useEffect(() => {
      document.documentElement.lang = lang
      document.documentElement.dir = langMeta(lang).dir
    }, [lang])
    const value = useMemo<Ctx>(() => {
      const dict = dictionaries[lang]!
      const t: Translate<K> = (key, params) => {
        let s: string = dict[key] ?? key
        if (params) for (const [k, v] of Object.entries(params)) s = s.replaceAll(`{${k}}`, String(v))
        return s
      }
      return { lang, t, setLang: (code) => setLang(pick(code)) }
    }, [lang])
    return <Context.Provider value={value}>{children}</Context.Provider>
  }

  function useT(): Ctx {
    const ctx = useContext(Context)
    if (!ctx) throw new Error('i18n: no provider')
    return ctx
  }

  return { Provider, useT }
}
