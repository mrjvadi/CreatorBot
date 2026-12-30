import { agentApi, type Person } from '../../../agentApi'
import { useT } from '../../../i18n'
import { Link } from '../../../lib'
import { Card, CardHeader } from '../../../ui'
import { useLive } from '../shared'
import { RequestsCard } from './RequestsCard'
import { AGENT } from './route'

const BATCH = 200
const MOST = 1000

// The service has no route for one person, so the list is read until found.
async function findPerson(id: number): Promise<Person | null> {
  for (let offset = 0; offset < MOST; offset += BATCH) {
    const page = await agentApi.people(BATCH, offset)
    const found = page.items.find((p) => p.id === id)
    if (found || offset + page.items.length >= page.total || page.items.length === 0) return found ?? null
  }
  return null
}

export function PersonPage({ id }: { id: string }) {
  const { t } = useT()
  const person = useLive(() => findPerson(Number(id)), [id]).data
  return (
    <div className="agn-stack">
      <Link to={`${AGENT}/people`} className="agn-back">{t('Back to {page}', { page: t('People') })}</Link>
      <Card as="section">
        <CardHeader title={<bdi dir="auto">{person?.name || (person?.username ? '@' + person.username : id)}</bdi>} />
        <p className="agn-sub"><bdi dir="ltr">{id}{person?.username ? ' · @' + person.username : ''}</bdi></p>
      </Card>
      <RequestsCard scope="people" id={Number(id)} />
    </div>
  )
}
