import { useT } from '@kit/i18n'
import { Notice, PageHead, Skeleton } from '@kit/ui'
import { Composer, type ComposerOptions } from './Composer'
import { DraftCard } from './DraftCard'
import { History } from './History'
import { draftExpired, type Source } from './types'
import { useListing } from './useListing'
import './broadcast.css'

export type BroadcastPageProps = ComposerOptions & {
  /** Must not change between renders: a new object rereads at once. */
  source: Source
  canSend: boolean
  sub?: string
  botUsername?: string
  /** Why nothing new can be started now, given what is listed. */
  blocked?: (statuses: string[]) => string | undefined
}

/** Write a message to many people, watch it go out, stop or delete it. */
export function BroadcastPage({ source, canSend, sub, botUsername, blocked, ...composer }: BroadcastPageProps) {
  const { t } = useT()
  const { data, error, reload } = useListing(source.list)
  const posts = data?.posts ?? []
  const draft = canSend && source.confirm ? posts.find((p) => (p.status === 'ready' || p.status === 'awaiting') && !draftExpired(p)) : undefined
  return (
    <div className="page-stack bc-page">
      <PageHead title={t('Broadcast message')} sub={sub && t(sub)} />
      {!canSend && <Notice kind="warn">{t('You may not send broadcasts; you only see their status.')}</Notice>}
      {error && <Notice kind="error" retry={reload}>{t(error)}</Notice>}
      {!data && !error && <Skeleton rows={5} />}
      {data && (
        <>
          {draft && <DraftCard key={draft.id + draft.status} post={draft} source={source} audience={data.audiences?.find((a) => a.key === draft.audience)?.label} botUsername={botUsername} reload={reload} />}
          {canSend && <Composer {...composer} source={source} audiences={data.audiences} blocked={blocked?.(posts.map((p) => p.status))} reload={reload} />}
          <History posts={posts.filter((p) => p !== draft)} audiences={data.audiences} source={source} canSend={canSend} reload={reload} />
        </>
      )}
    </div>
  )
}
