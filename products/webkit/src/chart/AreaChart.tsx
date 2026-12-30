import { useId, type CSSProperties, type ReactNode } from 'react'
import { at, Empty, ident, niceMax, SrTable, useActive, useWidth, type Fmt } from './parts'

export type AreaPoint = { label: string; value: number }

export function AreaChart({ points, format = ident, ariaLabel, emptyText = '—', height = 220, color = 'var(--c1)', yMax, unit, headerRight }: {
  points: AreaPoint[]; format?: Fmt; ariaLabel: string; emptyText?: ReactNode; height?: number; color?: string
  /** force the top of the y axis (e.g. 100 for percentages) */
  yMax?: number
  /** short unit shown in the tooltip after the value, e.g. «TON» */
  unit?: string
  headerRight?: ReactNode
}) {
  const [ref, w] = useWidth<HTMLDivElement>()
  const gid = useId().replace(/:/g, '')
  const { active, setActive, onKeyDown } = useActive(points.length)
  const hasData = points.length > 0 && points.some((p) => p.value > 0)
  if (!hasData) return <Empty text={emptyText} height={height} />
  const top = yMax ?? niceMax(Math.max(...points.map((p) => p.value)))
  const ticks = [0, 1, 2, 3, 4].map((i) => (top * i) / 4)
  const yl = ticks.map((v) => format(v))
  const padL = Math.max(28, Math.max(...yl.map((s) => s.length)) * 7 + 10)
  const padR = 12, padT = 10, padB = 26
  const W = Math.max(w, 200), H = height
  const iw = W - padL - padR, ih = H - padT - padB
  const n = points.length
  const x = (i: number) => padL + (n === 1 ? iw / 2 : (iw * i) / (n - 1))
  const y = (v: number) => padT + ih - (ih * Math.min(v, top)) / top
  const P = points.map((p, i) => [x(i), y(p.value)] as const)
  // monotone cubic (Fritsch-Carlson): never overshoots, so a line never dips below the data
  const dx = P.map((_, i) => (i < n - 1 ? at(P, i + 1)[0] - at(P, i)[0] : 0))
  const sl = P.map((_, i) => (i < n - 1 ? (at(P, i + 1)[1] - at(P, i)[1]) / (dx[i] || 1) : 0))
  const tg = P.map((_, i) => (i === 0 ? sl[0] ?? 0 : i === n - 1 ? sl[n - 2] ?? 0 : (sl[i - 1] ?? 0) * (sl[i] ?? 0) <= 0 ? 0 : ((sl[i - 1] ?? 0) + (sl[i] ?? 0)) / 2))
  for (let i = 0; i < n - 1; i++) {
    const m = sl[i] ?? 0
    if (m === 0) { tg[i] = 0; tg[i + 1] = 0; continue }
    const aa = (tg[i] ?? 0) / m, bb = (tg[i + 1] ?? 0) / m, h = Math.hypot(aa, bb)
    if (h > 3) { tg[i] = (3 * aa / h) * m; tg[i + 1] = (3 * bb / h) * m }
  }
  let d = `M${at(P, 0)[0]},${at(P, 0)[1]}`
  for (let i = 0; i < n - 1; i++) {
    const p1 = at(P, i), p2 = at(P, i + 1), w = (dx[i] ?? 0) / 3
    d += ` C${p1[0] + w},${p1[1] + w * (tg[i] ?? 0)} ${p2[0] - w},${p2[1] - w * (tg[i + 1] ?? 0)} ${p2[0]},${p2[1]}`
  }
  const area = `${d} L${at(P, n - 1)[0]},${padT + ih} L${at(P, 0)[0]},${padT + ih} Z`
  const maxLabels = Math.max(2, Math.floor(iw / 78))
  const step = Math.max(1, Math.ceil((n - 1) / (maxLabels - 1)))
  const xl: number[] = []
  for (let i = 0; i < n; i += step) xl.push(i)
  if (n > 1 && at(xl, xl.length - 1) !== n - 1 && n - 1 - at(xl, xl.length - 1) >= step * 0.6) xl.push(n - 1)
  const idxAt = (clientX: number) => {
    const r = ref.current!.getBoundingClientRect()
    const rel = (clientX - r.left - padL) / iw
    return Math.min(n - 1, Math.max(0, Math.round(rel * (n - 1))))
  }
  const a = active
  const tipLeft = a == null ? 0 : Math.min(W - 8, Math.max(8, at(P, a)[0]))
  return (
    <div className="cb-chart" ref={ref} dir="ltr" tabIndex={0} role="group" aria-label={ariaLabel}
      onKeyDown={onKeyDown} onBlur={() => setActive(null)}
      onPointerMove={(e) => setActive(idxAt(e.clientX))} onPointerLeave={() => setActive(null)} style={{ blockSize: H }}>
      {headerRight}
      {w > 0 && (
        <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`} aria-hidden="true" focusable="false">
          <defs>
            <linearGradient id={gid} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0" stopColor={color} stopOpacity=".24" /><stop offset="1" stopColor={color} stopOpacity=".02" />
            </linearGradient>
          </defs>
          {ticks.map((v, i) => (
            <g key={i}>
              <line className="cb-grid" x1={padL} x2={W - padR} y1={y(v)} y2={y(v)} />
              <text className="cb-axis" x={padL - 8} y={y(v) + 4} textAnchor="end">{at(yl, i)}</text>
            </g>
          ))}
          {xl.map((i) => <text key={i} className="cb-axis" x={x(i)} y={H - 6} textAnchor={i === 0 && n > 1 ? 'start' : i === n - 1 && n > 1 ? 'end' : 'middle'}>{at(points, i).label}</text>)}
          <path d={area} fill={`url(#${gid})`} />
          <path d={d} className="cb-line" stroke={color} />
          {a != null && <line className="cb-cursor" x1={at(P, a)[0]} x2={at(P, a)[0]} y1={padT} y2={padT + ih} />}
          {n <= 40 && P.map(([px, py], i) => <circle key={i} className="cb-dot" cx={px} cy={py} r={i === a ? 5 : 2.5} fill={i === a ? color : 'var(--surface)'} stroke={color} strokeWidth={i === a ? 2.5 : 1.75} opacity={i === a || n <= 14 ? 1 : 0} />)}
          {n > 40 && a != null && <circle cx={at(P, a)[0]} cy={at(P, a)[1]} r={5} fill={color} stroke="var(--surface)" strokeWidth="2" />}
        </svg>
      )}
      {a != null && (
        <div className="cb-tip" style={{ insetInlineStart: tipLeft, insetBlockStart: Math.max(0, at(P, a)[1] - 52), transform: 'translateX(-50%)' } as CSSProperties} role="status">
          <span className="cb-tip-l">{at(points, a).label}</span>
          <b>{format(at(points, a).value)}{unit ? ' ' + unit : ''}</b>
        </div>
      )}
      <SrTable caption={ariaLabel} rows={points.map((p) => [p.label, format(p.value)])} />
    </div>
  )
}
