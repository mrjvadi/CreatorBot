// Real Motion for every panel: one provider (LazyMotion + domAnimation so
// the bundle stays small), reduced-motion from the user, and a calm page
// entry that animates transform and opacity only. It never remounts a page
// on its own: the route key changes exactly when the page changes.
import type { ReactNode } from 'react'
import { LazyMotion, MotionConfig, domAnimation, useReducedMotion } from 'motion/react'
import * as m from 'motion/react-m'

export function MotionProvider({ children }: { children: ReactNode }) {
  return (
    <LazyMotion features={domAnimation} strict>
      <MotionConfig reducedMotion="user" transition={{ duration: 0.22, ease: [0.16, 1, 0.3, 1] }}>
        {children}
      </MotionConfig>
    </LazyMotion>
  )
}

/** Page entry: a short fade and rise, keyed by the route. */
export function PageMotion({ route, children }: { route: string; children: ReactNode }) {
  const reduce = useReducedMotion()
  return (
    <m.div
      key={route}
      initial={reduce ? false : { opacity: 0, y: 8 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: reduce ? 0 : 0.22, ease: [0.16, 1, 0.3, 1] }}
    >
      {children}
    </m.div>
  )
}

/** A card or section entering once, without staggering long lists. */
export function FadeIn({ children, className }: { children: ReactNode; className?: string }) {
  const reduce = useReducedMotion()
  return (
    <m.div
      className={className}
      initial={reduce ? false : { opacity: 0, y: 6 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: reduce ? 0 : 0.24, ease: [0.16, 1, 0.3, 1] }}
    >
      {children}
    </m.div>
  )
}

export { m }
