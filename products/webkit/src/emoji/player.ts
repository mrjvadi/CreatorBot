// The player of animated (TGS) emoji. An app that wants them moving registers a
// lazy loader once; the kit does not depend on any player, and without one the
// still picture is shown.

export type Animation = { destroy: () => void }
export type Player = { loadAnimation: (o: { container: Element; renderer: 'svg'; loop: boolean; autoplay: boolean; animationData: unknown }) => Animation }

let loader: (() => Promise<Player>) | undefined
let loaded: Promise<Player> | undefined

export function registerTgsPlayer(load: () => Promise<Player>) {
  loader = load
  loaded = undefined
}

export const canAnimate = () => loader !== undefined

export function tgsPlayer(): Promise<Player> {
  if (!loader) return Promise.reject(new Error('no player'))
  loaded ??= loader()
  return loaded
}

// A grid of hundreds must stay smooth, so only so many move at once.
const MOVING = 32
let moving = 0

/** A place to move, or null when the page already moves enough; call the result to give it back. */
export function takeSlot(): (() => void) | null {
  if (moving >= MOVING) return null
  moving++
  let taken = true
  return () => {
    if (taken) moving--
    taken = false
  }
}
