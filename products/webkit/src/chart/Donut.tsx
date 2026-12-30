import { useState, type ReactNode } from 'react'
import { at, Empty, ident, SERIES, SrTable, useActive, type Fmt } from './parts'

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
