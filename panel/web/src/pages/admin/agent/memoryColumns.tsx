import type { Person } from '../../../agentApi'
import { useT } from '../../../i18n'
import { n } from '../../../lib'
import { Badge, type Column } from '../../../ui'

const KIND_NAMES: Record<string, string> = {
  name: 'Name',
  gender: 'Gender',
  language: 'Language',
  style: 'Answer style',
  tech: 'Technology',
  news_topic: 'News topics',
  interest: 'Interests',
  job: 'Job',
  city: 'City',
  other: 'Other',
}

// What the agent knows of a person: how many facts of each kind, never which.
export function useMemoryColumns(): Column<Person>[] {
  const { t } = useT()
  return [
    {
      key: 'knows', header: t('What it knows'), cell: (p) => {
        const kinds = Object.entries(p.knows ?? {}).filter(([, count]) => count > 0)
        return (
          <span className="chips agn-knows">
            {p.learning === false && <Badge tone="warn">{t('Learning paused')}</Badge>}
            {kinds.map(([kind, count]) => <Badge key={kind}>{t(KIND_NAMES[kind] ?? kind)} {n(count)}</Badge>)}
            {p.learning !== false && kinds.length === 0 && '—'}
          </span>
        )
      },
    },
    { key: 'brief', header: t('Daily brief'), nowrap: true, cell: (p) => (p.brief?.on ? t('At {hour} o’clock', { hour: n(p.brief.hour) }) : '—') },
  ]
}
