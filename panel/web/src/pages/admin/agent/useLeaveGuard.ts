import { useEffect, useState } from 'react'

// destinationHash reads where a Navigation API event is going; TypeScript's
// DOM types do not have the event yet.
function destinationHash(e: Event): string | null {
  if (!('destination' in e)) return null
  const to = e.destination
  return typeof to === 'object' && to !== null && 'url' in to && typeof to.url === 'string' ? new URL(to.url).hash : null
}

// useLeaveGuard stops a move away from the agent's pages while there are
// unsaved changes. It returns where the person was going, to ask them.
//
// The move is refused before it happens (Navigation API): a hashchange
// listener would run after the app's router had already left the page. A
// browser without it still warns on closing and reloading.
export function useLeaveGuard(dirty: boolean, inside: string): { leavingTo: string | null; stay: () => void; leave: () => void } {
  const [leavingTo, setLeavingTo] = useState<string | null>(null)
  const [allowed, setAllowed] = useState(false)
  useEffect(() => {
    if (!dirty || allowed) return
    const unload = (e: BeforeUnloadEvent) => e.preventDefault()
    const move = (e: Event) => {
      const to = destinationHash(e)
      if (to === null || !e.cancelable || to === '#' + inside || to.startsWith('#' + inside + '/')) return
      e.preventDefault()
      setLeavingTo(to)
    }
    const navigation = 'navigation' in window && window.navigation instanceof EventTarget ? window.navigation : null
    window.addEventListener('beforeunload', unload)
    navigation?.addEventListener('navigate', move)
    return () => {
      window.removeEventListener('beforeunload', unload)
      navigation?.removeEventListener('navigate', move)
    }
  }, [dirty, allowed, inside])
  useEffect(() => {
    if (allowed && leavingTo) window.location.hash = leavingTo
  }, [allowed, leavingTo])
  return { leavingTo: allowed ? null : leavingTo, stay: () => setLeavingTo(null), leave: () => setAllowed(true) }
}
