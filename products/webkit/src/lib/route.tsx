// Routing is by hash ("#/codes/abc") on purpose: the app is served from one
// index.html under a prefix the hub chooses, and a hash route never asks the
// server for anything, so no server-side fallback and no knowledge of the
// prefix are needed on either side.

import { useEffect, useState, type AnchorHTMLAttributes, type CSSProperties, type ReactNode } from 'react'

export function useRoute(): string {
  const read = () => {
    const h = window.location.hash.replace(/^#/, '')
    return h.startsWith('/') ? h : '/'
  }
  const [route, setRoute] = useState(read)
  useEffect(() => {
    const on = () => setRoute(read())
    window.addEventListener('hashchange', on)
    return () => window.removeEventListener('hashchange', on)
  }, [])
  return route
}

export function navigate(to: string) {
  window.location.hash = to
}

export function Link({ to, children, ...rest }: { to: string; className?: string; style?: CSSProperties; children: ReactNode } & Omit<AnchorHTMLAttributes<HTMLAnchorElement>, 'href' | 'className' | 'style' | 'children'>) {
  return (
    <a href={'#' + to} {...rest}>
      {children}
    </a>
  )
}
