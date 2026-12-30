import { useCallback, useEffect, useState } from 'react'

function readStored(key: string): string | null {
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}

function writeStored(key: string, value: string) {
  try {
    localStorage.setItem(key, value)
  } catch {
    /* private mode */
  }
}

/** The sidebar's collapsed-to-rail state, remembered per product. */
export function useRail(storageKey: string): [boolean, () => void] {
  const [rail, setRail] = useState(() => readStored(storageKey + '.rail') === '1')
  const toggle = () =>
    setRail((r) => {
      writeStored(storageKey + '.rail', r ? '0' : '1')
      return !r
    })
  return [rail, toggle]
}

/** The five most recently opened pages, remembered per product. */
export function useRecent(storageKey: string): [string[], (path: string) => void] {
  const [recent, setRecent] = useState<string[]>(() => {
    try {
      return JSON.parse(readStored(storageKey + '.recent') ?? '[]')
    } catch {
      return []
    }
  })
  const remember = useCallback(
    (p: string) => {
      setRecent((r) => {
        const next = [p, ...r.filter((x) => x !== p)].slice(0, 5)
        writeStored(storageKey + '.recent', JSON.stringify(next))
        return next
      })
    },
    [storageKey],
  )
  return [recent, remember]
}

/** True once the page has scrolled a few pixels (the top bar then shows its line). */
export function useScrolled(): boolean {
  const [scrolled, setScrolled] = useState(false)
  useEffect(() => {
    const on = () => setScrolled(window.scrollY > 4)
    on()
    window.addEventListener('scroll', on, { passive: true })
    return () => window.removeEventListener('scroll', on)
  }, [])
  return scrolled
}

/** Ctrl/Cmd+K, or "/" outside a text field, opens the command palette. */
export function useSearchHotkey(open: () => void) {
  useEffect(() => {
    const on = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null
      const typing = !!el && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT' || el.isContentEditable)
      if ((e.key.toLowerCase() === 'k' && (e.ctrlKey || e.metaKey)) || (e.key === '/' && !typing && !e.ctrlKey && !e.metaKey)) {
        e.preventDefault()
        open()
      }
    }
    window.addEventListener('keydown', on)
    return () => window.removeEventListener('keydown', on)
  }, [open])
}
