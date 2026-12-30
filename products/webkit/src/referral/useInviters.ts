import { useState } from 'react'
import type { ReferralApi, ReferralTotals } from './api'
import { usePaged } from './paged'

/** The referral totals and the inviters, page by page. */
export function useInviters(api: ReferralApi) {
  const [totals, setTotals] = useState<ReferralTotals | null>(null)
  const list = usePaged(async (cursor) => {
    const r = await api.totals(cursor as number | null)
    setTotals(r)
    return { items: r.items ?? [], next: r.next }
  }, [api])
  return { ...list, totals }
}
