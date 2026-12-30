import type { ReactNode } from 'react'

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
