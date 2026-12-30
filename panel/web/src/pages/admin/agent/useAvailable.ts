import { useEffect, useState } from 'react'
import { ApiError } from '../../../api'

export type Availability = 'unknown' | 'yes' | 'no'

// useAvailable asks once whether a later version's route is there: it answers
// 404 until the service has it. Any other failure keeps the page, which then
// says what is wrong.
export function useAvailable(probe: () => Promise<unknown>): Availability {
  const [state, setState] = useState<Availability>('unknown')
  useEffect(() => {
    probe().then(
      () => setState('yes'),
      (e: unknown) => setState(e instanceof ApiError && e.status === 404 ? 'no' : 'yes'),
    )
    // asked once per visit of the agent's pages
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  return state
}
