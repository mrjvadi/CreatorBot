import { Fragment, type ReactNode } from 'react'

// rich fills the {name} placeholders of a translated sentence with React
// nodes (a <code> command, a link) instead of plain text: pass t(key) without
// params and the nodes here.
export function rich(s: string, parts: Record<string, ReactNode>): ReactNode {
  const out: ReactNode[] = []
  const re = /\{(\w+)\}/g
  let last = 0
  let m: RegExpExecArray | null
  while ((m = re.exec(s))) {
    const name = m[1]!
    if (!(name in parts)) continue
    if (m.index > last) out.push(s.slice(last, m.index))
    out.push(<Fragment key={out.length}>{parts[name]}</Fragment>)
    last = m.index + m[0].length
  }
  if (last < s.length) out.push(s.slice(last))
  return <>{out}</>
}
