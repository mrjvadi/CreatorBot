import { useCallback, useEffect, useState } from 'react'
import { describe } from '@kit/lib'
import { draftExpired, type Listing, type Post } from './types'

const POLL_MS = 2500

const live = (p: Post) =>
  p.status === 'queued' || p.status === 'running' || ((p.status === 'awaiting' || p.status === 'ready') && !draftExpired(p)) ||
  (p.delete_requested_at != null && (p.deleted ?? 0) < (p.messages ?? 0))

/** The posts, reread while one of them is moving. A refresh keeps what is on screen. */
export function useListing(list: () => Promise<Listing>) {
  const [data, setData] = useState<Listing | null>(null)
  const [error, setError] = useState('')
  const load = useCallback(() => {
    list().then(
      (d) => { setData(d); setError('') },
      (e) => setError(describe(e)),
    )
  }, [list])
  useEffect(load, [load])
  const moving = data?.posts.some(live)
  useEffect(() => {
    if (!moving) return
    const id = window.setInterval(load, POLL_MS)
    return () => window.clearInterval(id)
  }, [moving, load])
  return { data, error, reload: load }
}
