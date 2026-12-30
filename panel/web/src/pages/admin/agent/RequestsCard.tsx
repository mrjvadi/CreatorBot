import { useState } from 'react'
import { agentRequests, type RequestScope, type StandingRequest } from '../../../agentRequestsApi'
import { useT } from '../../../i18n'
import { n, when } from '../../../lib'
import { Button, Card, CardHeader, Confirm, ErrorState, Skeleton } from '../../../ui'
import { useFail, useLive } from '../shared'
import { describeRequest } from './requestWords'

// The standing requests of one group or person. They come from what people say,
// so here they can only be read and removed.
export function RequestsCard({ scope, id }: { scope: RequestScope; id: number }) {
  const { t } = useT()
  const list = useLive(() => agentRequests.list(scope, id), [scope, id])
  const fail = useFail()
  const [asking, setAsking] = useState<StandingRequest | null>(null)
  const [busy, setBusy] = useState(false)
  const remove = async () => {
    if (!asking) return
    setBusy(true)
    try {
      await agentRequests.remove(scope, id, asking.id)
      list.reload()
    } catch (e) {
      fail(e)
    }
    setBusy(false)
    setAsking(null)
  }
  const data = list.data
  return (
    <Card as="section">
      <CardHeader title={t('Standing requests')} lead={data ? t('{n} of {max}', { n: n(data.items.length), max: n(data.max) }) : undefined} />
      {list.loading && <Skeleton.List rows={2} />}
      {!list.loading && !data && <ErrorState error={list.error} onRetry={list.reload} />}
      {data && data.items.length === 0 && <p className="agn-sub">{t('Nothing has been asked of it yet.')}</p>}
      {data && (
        <ul className="agn-rows">
          {data.items.map((r) => (
            <li key={r.id}>
              <div>
                <p className="agn-text" dir="auto">{describeRequest(r, t)}</p>
                <span className="agn-sub">{when(r.created_at, 'date')}</span>
              </div>
              <Button size="sm" variant="ghost" onClick={() => setAsking(r)}>{t('Remove')}</Button>
            </li>
          ))}
        </ul>
      )}
      <Confirm
        open={asking !== null}
        title={t('Remove this request?')}
        consequence={asking ? describeRequest(asking, t) : ''}
        confirmLabel={t('Remove')}
        busy={busy}
        onConfirm={() => void remove()}
        onClose={() => setAsking(null)}
      />
    </Card>
  )
}
