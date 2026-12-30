import { useEffect, useRef, useState } from 'react'

/**
 * Keeps a snapshot for the alert centre fresh: `collect` runs once the subject
 * (the signed-in admin) is known and then every `everyMs`. A source that fails
 * should simply leave its part of the snapshot empty; `collect` decides that.
 */
export function usePolledSnapshot<S, R>(subject: S | undefined, empty: R, collect: (subject: S) => Promise<R>, everyMs = 120_000): R {
  const [snapshot, setSnapshot] = useState<R>(empty)
  const latest = useRef(collect)
  latest.current = collect
  useEffect(() => {
    if (!subject) return
    let live = true
    const load = async () => {
      const next = await latest.current(subject)
      if (live) setSnapshot(next)
    }
    load()
    const timer = window.setInterval(load, everyMs)
    return () => {
      live = false
      window.clearInterval(timer)
    }
  }, [subject, everyMs])
  return snapshot
}
