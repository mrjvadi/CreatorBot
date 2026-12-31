import { Bars } from './chart'
import { langMeta, useT } from './i18n'
import { n } from './lib'

// DayChart: one bar per day (a count), today highlighted. Built on the chart
// kit; the labels are short local dates.
export function DayChart({ days, unitKey, label, height = 200 }: { days: { day: string; count: number }[]; unitKey: string; label: string; height?: number }) {
  const { t, lang } = useT()
  const fmt = new Intl.DateTimeFormat(langMeta(lang).locale, { month: 'short', day: 'numeric', numberingSystem: 'latn' })
  const name = (iso: string) => {
    const d = new Date(iso + 'T00:00:00')
    return isNaN(d.getTime()) ? iso : fmt.format(d)
  }
  const total = days.reduce((a, d) => a + d.count, 0)
  return (
    <Bars
      items={days.map((d) => ({ label: name(d.day), value: d.count }))}
      format={(v) => n(Math.round(v))}
      height={height}
      ariaLabel={`${label}: ${t(unitKey, { n: n(total) })}`}
      emptyText={t('No data yet')}
    />
  )
}
