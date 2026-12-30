import type { CSSProperties, ReactNode } from 'react'
import { at, Empty, ident, niceMax, SrTable, useActive, useWidth, type Fmt } from './parts'

export type BarItem = { label: string; value: number; /** highlight this bar (default: the last one) */ hot?: boolean; /** overrides the bar colour */ color?: string }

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
  const colorOf = (i: number) => items[i]?.color ?? singleColor ?? (!highlightLast ? 'var(--c1)' : (hotIdx >= 0 ? i === hotIdx : i === items.length - 1) ? 'var(--c-hot)' : 'var(--c-bar)')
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
