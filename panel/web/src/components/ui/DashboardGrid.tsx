import type { ReactNode } from 'react'
import { LazyMotion, domAnimation, useReducedMotion } from 'motion/react'
import * as m from 'motion/react-m'

export function DashboardGrid({ className, children }: { className: string; children: ReactNode }) {
  const reduce = useReducedMotion()
  return (
    <LazyMotion features={domAnimation} strict>
      <m.div className={'nil-grid nil:grid nil:grid-cols-12 nil:min-w-0 nil:tabular-nums ' + className}
        initial={reduce ? false : { opacity: 0.8, y: 6 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{ duration: reduce ? 0 : 0.24, ease: [0.16, 1, 0.3, 1] }}>
        {children}
      </m.div>
    </LazyMotion>
  )
}
