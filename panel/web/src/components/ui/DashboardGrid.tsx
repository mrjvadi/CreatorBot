import type { ReactNode } from 'react'
import { m } from '@kit/components/motion'
import { useReducedMotion } from 'motion/react'

export function DashboardGrid({ className, children }: { className: string; children: ReactNode }) {
  const reduce = useReducedMotion()
  return (
    <m.div
      className={'nil-grid nil:grid nil:grid-cols-12 nil:min-w-0 nil:tabular-nums ' + className}
      initial={reduce ? false : { opacity: 0.8, y: 6 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: reduce ? 0 : 0.24, ease: [0.16, 1, 0.3, 1] }}
    >
      {children}
    </m.div>
  )
}
