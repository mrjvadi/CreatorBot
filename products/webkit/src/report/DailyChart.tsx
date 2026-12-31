// Joins (or views) per day, with the days of an outage marked, and the outages
// in words.

import { Bars } from '../chart'
import { currentLocale, useT } from '../i18n'
import { n, when } from '../lib'
import type { Day, Gap } from './api'

const DAY_MS = 86_400_000

const tehranDay = new Intl.DateTimeFormat('en-CA', { timeZone: 'Asia/Tehran' })

/** The days an outage covers, so one with no event still shows. */
function outageDays(gaps: Gap[]): Set<string> {
  const out = new Set<string>()
  for (const g of gaps) {
    const end = g.closed_at ? Date.parse(g.returned_at ?? g.closed_at) : Date.now()
    for (let at = Date.parse(g.valid_until); at < end + DAY_MS && out.size < 90; at += DAY_MS) {
      out.add(tehranDay.format(Math.min(at, end)))
    }
  }
  return out
}

export function DailyChart({ days, gaps }: { days: Day[]; gaps: Gap[] }) {
  const { t } = useT()
  const out = outageDays(gaps)
  const byDay = new Map(days.map((d) => [d.day, d]))
  const all = [...new Set([...byDay.keys(), ...out])].sort()
  const short = new Intl.DateTimeFormat(currentLocale, { month: 'short', day: 'numeric', numberingSystem: 'latn' })
  const joins = days.some((d) => d.joined > 0)
  const items = all.map((day) => ({
    label: short.format(new Date(day + 'T12:00:00Z')),
    value: (joins ? byDay.get(day)?.joined : byDay.get(day)?.views) ?? 0,
    color: out.has(day) ? 'var(--c-hot)' : 'var(--c1)',
  }))
  const title = joins ? t('Members gained per day') : t('Views per day')
  return (
    <section className="card report-chart">
      <h2>{title}</h2>
      <Bars items={items} ariaLabel={title} format={(v) => n(v)} height={180} emptyText={t('No event yet')} />
      {gaps.length > 0 && (
        <ul className="report-gaps">
          {gaps.map((g) => (
            <li key={g.found_at}>
              {t('Out of the channel from {from} until {to}', { from: when(g.valid_until), to: g.returned_at ? when(g.returned_at) : t('now') })}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
