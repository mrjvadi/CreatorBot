// The four faces of a list: loading, failed, empty, rows with «load more».
import type { ReactNode } from 'react'
import { Loader2, type LucideIcon } from 'lucide-react'
import { useT } from '../i18n'
import { Empty, Notice, Skeleton } from '../ui'

type Props = {
  list: { state: 'loading' | 'ok' | 'error'; error: string; more: boolean; busy: boolean; reload: () => void; loadMore: () => void }
  count: number
  empty: { title: string; text: string; icon: LucideIcon }
  children: ReactNode
}

export function Paged({ list, count, empty, children }: Props) {
  const { t } = useT()
  if (list.state === 'loading') return <Skeleton rows={5} />
  if (list.state === 'error' && count === 0)
    return (
      <Notice kind="error" retry={list.reload}>
        {t(list.error)}
      </Notice>
    )
  if (count === 0)
    return (
      <Empty title={empty.title} icon={empty.icon}>
        <p>{empty.text}</p>
      </Empty>
    )
  return (
    <>
      <ul className="card pad-0 pay-list">{children}</ul>
      {list.state === 'error' && (
        <Notice kind="error" retry={list.loadMore}>
          {t(list.error)}
        </Notice>
      )}
      {list.more && (
        <button type="button" className="secondary pay-more" disabled={list.busy} onClick={list.loadMore}>
          {list.busy && <Loader2 className="spin" aria-hidden />} {t('Show older')}
        </button>
      )}
    </>
  )
}
