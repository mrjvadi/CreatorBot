/* CreatorBot chart kit v1 (2026-12-10). Same file in the three apps (src/chart.tsx + src/chart.css).
   Depends on react only: every label and number formatter comes in as a prop.
   Time always runs left to right inside an LTR svg; text (labels) is whatever the caller passes (Persian ok).
   Each chart has: empty state, hover + keyboard tooltip (focus the chart, arrow keys), aria-label sentence,
   and a visually hidden data table. Colours come from tokens.css (--c1..--c6, --c-hot, --c-bar, --c-grid, --c-track). */
import { useEffect, useId, useRef, useState, type CSSProperties, type KeyboardEvent, type ReactNode } from 'react'

const at = <T,>(a: readonly T[], i: number): T => a[i] as T
export type Fmt = (v: number) => string
const ident: Fmt = (v) => String(Math.round(v * 100) / 100)
const SERIES = ['var(--c1)', 'var(--c2)', 'var(--c3)', 'var(--c4)', 'var(--c5)', 'var(--c6)']

function useWidth<T extends HTMLElement>(): [React.RefObject<T | null>, number] {
  const ref = useRef<T>(null)
  const [w, setW] = useState(0)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const set = () => setW(Math.round(el.getBoundingClientRect().width))
    set()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(set)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  return [ref, w]
}

/** nice upper bound + 4 steps (0 .. max) */
function niceMax(v: number): number {
  if (!(v > 0)) return 4
  const e = Math.pow(10, Math.floor(Math.log10(v)))
  for (const m of [1, 1.2, 1.6, 2, 2.4, 3, 4, 5, 6, 8, 10]) if (m * e * 1 >= v) return Math.max(4, m * e)
  return 10 * e
}

function Empty({ text, height }: { text: ReactNode; height: number }) {
  return (
    <div className="cb-empty" style={{ minBlockSize: height }}>
      <span aria-hidden className="cb-empty-bars"><i /><i /><i /><i /></span>
      <span>{text}</span>
    </div>
  )
}

function SrTable({ caption, rows, head }: { caption: string; rows: [string, string][]; head?: [string, string] }) {
  return (
    <div className="cb-sr">
      <table>
        <caption>{caption}</caption>
        {head && <thead><tr><th scope="col">{head[0]}</th><th scope="col">{head[1]}</th></tr></thead>}
        <tbody>{rows.map(([a, b], i) => <tr key={i}><th scope="row">{a}</th><td>{b}</td></tr>)}</tbody>
      </table>
    </div>
  )
}

/** shared keyboard model: arrows move the active index, Escape clears */
function useActive(count: number) {
  const [active, setActive] = useState<number | null>(null)
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'Escape') return setActive(null)
    const next = e.key === 'ArrowLeft' || e.key === 'ArrowDown' ? -1 : e.key === 'ArrowRight' || e.key === 'ArrowUp' ? 1 : e.key === 'Home' ? -99 : e.key === 'End' ? 99 : 0
    if (!next) return
    e.preventDefault()
    setActive((a) => {
      if (next === -99) return 0
      if (next === 99) return count - 1
      const cur = a ?? (next > 0 ? -1 : count)
      return Math.min(count - 1, Math.max(0, cur + next))
    })
  }
  return { active, setActive, onKeyDown }
}

// ── AreaChart ──────────────────────────────────────────────────────────────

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

// ── Bars ───────────────────────────────────────────────────────────────────

export type BarItem = { label: string; value: number; /** highlight this bar (default: the last one) */ hot?: boolean }

export function Bars({ items, format = ident, ariaLabel, emptyText = '—', height = 200, highlightLast = true, singleColor }: {
  items: BarItem[]; format?: Fmt; ariaLabel: string; emptyText?: ReactNode; height?: number
  /** the last bar uses --c-hot and the others --c-bar (default true); false = every bar --c1 */
  highlightLast?: boolean
  singleColor?: string
}) {
  const [ref, w] = useWidth<HTMLDivElement>()
  const { active, setActive, onKeyDown } = useActive(items.length)
  if (!items.length || !items.some((b) => b.value > 0)) return <Empty text={emptyText} height={height} />
  const top = niceMax(Math.max(...items.map((b) => b.value)))
  const ticks = [0, 1, 2, 3, 4].map((i) => (top * i) / 4)
  const yl = ticks.map((v) => format(v))
  const padL = Math.max(28, Math.max(...yl.map((s) => s.length)) * 7 + 10), padR = 8, padT = 10, padB = 26
  const W = Math.max(w, 200), H = height
  const iw = W - padL - padR, ih = H - padT - padB
  const slot = iw / items.length
  const bw = Math.max(4, Math.min(34, slot * 0.58))
  const y = (v: number) => padT + ih - (ih * v) / top
  const maxLabels = Math.max(2, Math.floor(iw / 64))
  const step = Math.max(1, Math.ceil(items.length / maxLabels))
  const hotIdx = items.findIndex((b) => b.hot)
  const colorOf = (i: number) => singleColor ?? (!highlightLast ? 'var(--c1)' : (hotIdx >= 0 ? i === hotIdx : i === items.length - 1) ? 'var(--c-hot)' : 'var(--c-bar)')
  const a = active
  return (
    <div className="cb-chart" ref={ref} dir="ltr" tabIndex={0} role="group" aria-label={ariaLabel} onKeyDown={onKeyDown} onBlur={() => setActive(null)} onPointerLeave={() => setActive(null)} style={{ blockSize: H }}>
      {w > 0 && (
        <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`} aria-hidden="true" focusable="false">
          {ticks.map((v, i) => (
            <g key={i}>
              <line className="cb-grid" x1={padL} x2={W - padR} y1={y(v)} y2={y(v)} />
              <text className="cb-axis" x={padL - 8} y={y(v) + 4} textAnchor="end">{at(yl, i)}</text>
            </g>
          ))}
          {items.map((b, i) => {
            const cx = padL + slot * i + slot / 2
            const h = Math.max(b.value > 0 ? 3 : 0, (ih * b.value) / top)
            return (
              <g key={i} onPointerEnter={() => setActive(i)}>
                <rect x={padL + slot * i} y={padT} width={slot} height={ih} fill="transparent" />
                <rect className="cb-bar" x={cx - bw / 2} y={padT + ih - h} width={bw} height={h} rx={Math.min(5, bw / 2)} fill={colorOf(i)} opacity={a == null || a === i ? 1 : 0.55} />
                {i % step === 0 && <text className="cb-axis" x={cx} y={H - 6} textAnchor="middle">{b.label}</text>}
              </g>
            )
          })}
        </svg>
      )}
      {a != null && (
        <div className="cb-tip" role="status" style={{ insetInlineStart: Math.min(W - 8, Math.max(8, padL + slot * a + slot / 2)), insetBlockStart: Math.max(0, y(at(items, a).value) - 52), transform: 'translateX(-50%)' } as CSSProperties}>
          <span className="cb-tip-l">{at(items, a).label}</span>
          <b>{format(at(items, a).value)}</b>
        </div>
      )}
      <SrTable caption={ariaLabel} rows={items.map((p) => [p.label, format(p.value)])} />
    </div>
  )
}

// ── Donut ──────────────────────────────────────────────────────────────────

export type Slice = { label: string; value: number; /** css colour; default from --c1..--c6 */ color?: string }

export function Donut({ slices, format = ident, percent, ariaLabel, emptyText = '—', centerValue, centerLabel, size = 148, maxSlices = 5 }: {
  slices: Slice[]; format?: Fmt; /** percent formatter, e.g. v => n(v) + '٪' */ percent?: Fmt
  ariaLabel: string; emptyText?: ReactNode; centerValue?: string; centerLabel?: string; size?: number; maxSlices?: number
}) {
  const [hover, setHover] = useState<number | null>(null)
  const { active, setActive, onKeyDown } = useActive(slices.length)
  const live = slices.filter((s) => s.value > 0).sort((p, q) => q.value - p.value)
  const total = live.reduce((s, x) => s + x.value, 0)
  if (!live.length) return <Empty text={emptyText} height={size} />
  const shown = live.length > maxSlices ? [...live.slice(0, maxSlices - 1), { label: '…', value: live.slice(maxSlices - 1).reduce((s, x) => s + x.value, 0), color: 'var(--c6)' }] : live
  const pct = percent ?? ((v: number) => Math.round(v) + '%')
  const r = size / 2 - 11, c = size / 2, circ = 2 * Math.PI * r, gap = shown.length > 1 ? 2.5 : 0
  let acc = 0
  const arcs = shown.map((s, i) => {
    const len = (s.value / total) * circ
    const out = { s, i, dash: Math.max(0, len - gap), off: -acc }
    acc += len
    return out
  })
  const hi = active ?? hover
  const cur = hi != null ? at(shown, hi) : null
  return (
    <div className="cb-donut" tabIndex={0} role="group" aria-label={ariaLabel} onKeyDown={onKeyDown} onBlur={() => setActive(null)}>
      <div className="cb-donut-ring" style={{ inlineSize: size, blockSize: size }} dir="ltr">
        <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} aria-hidden="true" focusable="false">
          <circle cx={c} cy={c} r={r} fill="none" stroke="var(--c-track)" strokeWidth="15" />
          <g transform={`rotate(-90 ${c} ${c})`}>
            {arcs.map(({ s, i, dash, off }) => (
              <circle key={i} className="cb-arc" cx={c} cy={c} r={r} fill="none" stroke={s.color ?? SERIES[i % SERIES.length]} strokeWidth={hi === i ? 18 : 15} strokeDasharray={`${dash} ${circ - dash}`} strokeDashoffset={off} opacity={hi == null || hi === i ? 1 : 0.45}
                onPointerEnter={() => setHover(i)} onPointerLeave={() => setHover(null)} />
            ))}
          </g>
        </svg>
        <div className="cb-donut-mid">
          <b>{cur ? format(cur.value) : centerValue ?? format(total)}</b>
          <span>{cur ? cur.label : centerLabel}</span>
        </div>
      </div>
      <ul className="cb-legend">
        {shown.map((s, i) => (
          <li key={i} className={hi === i ? 'is-on' : undefined} onPointerEnter={() => setHover(i)} onPointerLeave={() => setHover(null)}>
            <i style={{ background: s.color ?? SERIES[i % SERIES.length] }} aria-hidden />
            <span className="cb-legend-l">{s.label}</span>
            <b className="cb-legend-v">{format(s.value)}</b>
            <span className="cb-legend-p">{pct((s.value / total) * 100)}</span>
          </li>
        ))}
      </ul>
      <SrTable caption={ariaLabel} rows={live.map((s) => [s.label, format(s.value) + ' (' + pct((s.value / total) * 100) + ')'])} />
    </div>
  )
}

// ── Progress ───────────────────────────────────────────────────────────────

export type ProgressTone = 'accent' | 'ok' | 'warn' | 'danger' | 'hot'

/** 6px track. `value`/`max` give the fill; `tone` default switches by percent when `auto` is true (>=90 danger, >=75 warn). */
export function Progress({ value, max = 100, tone = 'accent', auto, ariaLabel, label, valueText, size = 'md' }: {
  value: number; max?: number; tone?: ProgressTone; auto?: boolean; ariaLabel: string
  /** optional text row above the bar (start side) */ label?: ReactNode
  /** optional text row above the bar (end side), e.g. «۸۵٪» */ valueText?: ReactNode
  size?: 'sm' | 'md'
}) {
  const pct = max > 0 ? Math.min(100, Math.max(0, (value / max) * 100)) : 0
  const t: ProgressTone = auto ? (pct >= 90 ? 'danger' : pct >= 75 ? 'warn' : tone) : tone
  return (
    <div className={'cb-progress cb-' + size}>
      {(label != null || valueText != null) && <div className="cb-progress-row"><span>{label}</span><b>{valueText}</b></div>}
      <div className="cb-track" role="progressbar" aria-label={ariaLabel} aria-valuemin={0} aria-valuemax={max} aria-valuenow={Math.min(max, Math.max(0, value))}>
        <div className={'cb-fill cb-fill-' + t} style={{ inlineSize: pct + '%' }} />
      </div>
    </div>
  )
}

// ── Spark ──────────────────────────────────────────────────────────────────

/** tiny trend line for KPI cards. Draw it only when you have real history (>= 2 points). */
export function Spark({ values, ariaLabel, color = 'var(--c1)', width = 88, height = 30, fluid }: { values: number[]; ariaLabel: string; color?: string; width?: number; height?: number; /** stretch to the container width (the SVG scales, strokes stay 1.75px) */ fluid?: boolean }) {
  const gid = useId().replace(/:/g, '')
  if (values.length < 2) return null
  const lo = Math.min(...values), hi = Math.max(...values), span = hi - lo || 1
  const pts = values.map((v, i) => [2 + ((width - 4) * i) / (values.length - 1), height - 3 - ((height - 6) * (v - lo)) / span] as const)
  const d = pts.map(([px, py], i) => (i ? 'L' : 'M') + px.toFixed(1) + ',' + py.toFixed(1)).join(' ')
  return (
    <svg className="cb-spark" style={{ direction: 'ltr', ...(fluid ? { inlineSize: '100%' } : null) }} width={fluid ? undefined : width} height={height} viewBox={`0 0 ${width} ${height}`} preserveAspectRatio={fluid ? 'none' : undefined} role="img" aria-label={ariaLabel}>
      <defs><linearGradient id={gid} x1="0" y1="0" x2="0" y2="1"><stop offset="0" stopColor={color} stopOpacity=".28" /><stop offset="1" stopColor={color} stopOpacity="0" /></linearGradient></defs>
      <path d={`${d} L${width - 2},${height} L2,${height} Z`} fill={`url(#${gid})`} />
      <path d={d} fill="none" stroke={color} strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
    </svg>
  )
}
