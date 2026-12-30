// A stack of screens kept in memory: the address bar holds Telegram's launch
// data and is left alone, and Telegram's BackButton pops the stack.

import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { on, setBackButton } from './telegram'

export type Screen = { name: string; params: Record<string, string> }

type Router = {
  screen: Screen
  depth: number
  push: (name: string, params?: Record<string, string>) => void
  replace: (name: string, params?: Record<string, string>) => void
  back: () => void
  /** Switches the bottom tab: a fresh stack. */
  tab: (name: string) => void
}

const Context = createContext<Router | null>(null)

export function RouterProvider({ home, initial, children }: { home: string; initial?: Screen; children: ReactNode }) {
  const [stack, setStack] = useState<Screen[]>(() => (initial && initial.name !== home ? [{ name: home, params: {} }, initial] : [{ name: home, params: {} }]))
  const scroll = useRef<number[]>([])
  const push = useCallback((name: string, params: Record<string, string> = {}) => {
    scroll.current.push(window.scrollY)
    setStack((s) => [...s, { name, params }])
  }, [])
  const replace = useCallback((name: string, params: Record<string, string> = {}) => setStack((s) => [...s.slice(0, -1), { name, params }]), [])
  const back = useCallback(() => setStack((s) => (s.length > 1 ? s.slice(0, -1) : s)), [])
  const tab = useCallback((name: string) => {
    scroll.current = []
    setStack([{ name, params: {} }])
  }, [])

  const depth = stack.length
  const screen = stack[depth - 1]!
  const restore = useRef<number>(0)
  const prevDepth = useRef(depth)
  useLayoutEffect(() => {
    restore.current = depth < prevDepth.current ? (scroll.current.pop() ?? 0) : 0
    prevDepth.current = depth
    window.scrollTo(0, restore.current)
  }, [screen.name, depth])
  useEffect(() => {
    setBackButton(depth > 1)
  }, [depth])
  useEffect(() => on('back_button_pressed', back), [back])

  const value = useMemo(() => ({ screen, depth, push, replace, back, tab }), [screen, depth, push, replace, back, tab])
  return <Context.Provider value={value}>{children}</Context.Provider>
}

export function useRouter(): Router {
  const r = useContext(Context)
  if (!r) throw new Error('router: no provider')
  return r
}
