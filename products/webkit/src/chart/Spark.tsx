import { useId } from 'react'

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

