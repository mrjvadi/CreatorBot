import type { ReactNode } from 'react'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { qualityNumber } from './groups'

/** «۷۲۰p» (digits as the page shows them), «؟» when the quality is unknown. */
export function QualityChip({ quality }: { quality?: string }) {
  const { t } = useT()
  const q = qualityNumber(quality)
  if (q === 0) return <span className="muted" aria-label={t('Quality unknown')}>؟</span>
  return <bdi dir="ltr">{n(q, { useGrouping: false })}p</bdi>
}

/** «زیرنویس» or «دوبله» as a small tag after the quality; nothing when the source did not say. */
export function VariantTag({ variant }: { variant?: string }) {
  const { t } = useT()
  if (variant !== 'sub' && variant !== 'dub') return null
  return <span className={`ar-variant is-${variant}`}>{variant === 'sub' ? t('Subtitled') : t('Dubbed')}</span>
}

type Props = { on: boolean; onClick: () => void; children: ReactNode; title?: string; label?: boolean; tool?: boolean }

// A pressable choice: one file, every quality of an episode (the label), or a
// whole season (the tool). It is a checkbox for a keyboard and a screen reader.
export function SelectChip({ on, onClick, children, title, label, tool }: Props) {
  const cls = ['ar-chip', label && 'is-label', tool && 'is-tool'].filter(Boolean).join(' ')
  return (
    <button type="button" role="checkbox" aria-checked={on} className={cls} title={title} onClick={onClick}>
      {children}
    </button>
  )
}
