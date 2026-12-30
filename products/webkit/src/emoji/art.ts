// Draws one custom emoji into an element, for React and for the editor's chips
// alike. The plain emoji stands there until a picture is ready, and stays if
// none can be had. It moves only while on screen, never for someone who asked
// for less motion, and only so many at once.

import { fileUrl, type Kind } from './api'
import { emojiMeta, type Meta } from './meta'
import { canAnimate, takeSlot, tgsPlayer, type Animation } from './player'

/** Only the id is needed; what is left out is asked of the server. */
export type Art = { id: string; alt?: string; kind?: Kind; repaint?: boolean }

const STILL = '(prefers-reduced-motion: reduce)'
const UNKNOWN = '▫️'

/** Returns what takes the drawing down again. */
export function mountEmoji(host: HTMLElement, art: Art): () => void {
  plain(host, art.alt)
  if (typeof IntersectionObserver === 'undefined') return () => undefined
  const media = matchMedia(STILL)
  let stop: (() => void) | undefined
  let seen = false
  const redraw = () => {
    stop?.()
    host.classList.remove('repaint')
    plain(host, art.alt)
    stop = seen ? draw(host, art, media.matches) : undefined
  }
  const watch = new IntersectionObserver(
    ([entry]) => {
      if (!!entry?.isIntersecting === seen) return
      seen = !seen
      if (seen) media.addEventListener('change', redraw)
      else media.removeEventListener('change', redraw)
      redraw()
    },
    { rootMargin: '120px' },
  )
  watch.observe(host)
  return () => {
    watch.disconnect()
    media.removeEventListener('change', redraw)
    stop?.()
  }
}

function plain(host: HTMLElement, alt = UNKNOWN) {
  const el = host.ownerDocument.createElement('span')
  el.className = 'em-alt'
  el.textContent = alt
  host.replaceChildren(el)
}

type Stage = { host: HTMLElement; meta: Meta; gone: boolean; undo: (() => void)[] }

function draw(host: HTMLElement, art: Art, reduced: boolean): () => void {
  const stage: Stage = { host, meta: { id: art.id, alt: art.alt ?? UNKNOWN, kind: art.kind ?? 'static', repaint: art.repaint }, gone: false, undo: [] }
  const start = (meta: Meta | null) => {
    if (stage.gone || !meta) return
    stage.meta = { ...meta, alt: art.alt ?? meta.alt }
    plain(host, stage.meta.alt)
    const moves = !reduced && meta.kind !== 'static' && (meta.kind === 'video' || canAnimate())
    const free = moves ? takeSlot() : null
    if (!free) return still(stage)
    stage.undo.push(free)
    if (meta.kind === 'video') video(stage, true, () => still(stage))
    else lottie(stage, true, () => still(stage))
  }
  if (art.kind) start(stage.meta)
  else emojiMeta(art.id).then(start, () => undefined) // asked again next time
  return () => {
    stage.gone = true
    stage.undo.forEach((f) => f())
  }
}

/** The thumbnail; a moving emoji without one shows its own first frame. */
function still(stage: Stage) {
  const { id, kind } = stage.meta
  const img = stage.host.ownerDocument.createElement('img')
  img.alt = ''
  img.decoding = 'async'
  load(stage, img, 'load', () => {
    if (kind === 'video') video(stage, false)
    else if (kind === 'animated' && canAnimate()) lottie(stage, false)
  })
  img.src = fileUrl(id, true)
}

function video(stage: Stage, moving: boolean, failed?: () => void) {
  const v = stage.host.ownerDocument.createElement('video')
  Object.assign(v, { muted: true, loop: true, autoplay: moving, playsInline: true, preload: 'auto' })
  load(stage, v, 'loadeddata', failed)
  v.src = fileUrl(stage.meta.id)
  stage.undo.push(() => v.pause())
}

/** Adds a picture out of sight and puts it in the plain emoji's place once ready. */
function load(stage: Stage, el: HTMLElement, ready: string, failed?: () => void) {
  el.classList.add('em-loading')
  el.addEventListener(ready, () => !stage.gone && reveal(stage, el), { once: true })
  el.addEventListener(
    'error',
    () => {
      el.remove()
      if (!stage.gone) failed?.()
    },
    { once: true },
  )
  stage.host.appendChild(el)
}

function reveal(stage: Stage, el: HTMLElement) {
  el.classList.remove('em-loading')
  if (stage.meta.repaint) stage.host.classList.add('repaint')
  stage.host.replaceChildren(el)
}

// The unpacked TGS of an id never changes; the player alters what it is given,
// so the text is kept and read anew for each.
const KEPT = 200
const drawings = new Map<string, Promise<string>>()

function drawing(id: string): Promise<string> {
  let text = drawings.get(id)
  if (!text) {
    text = fetch(fileUrl(id), { credentials: 'same-origin' }).then((r) => (r.ok ? r.text() : Promise.reject(new Error('emoji file'))))
    if (drawings.size >= KEPT) drawings.clear()
    drawings.set(id, text)
    text.catch(() => drawings.delete(id))
  }
  return text
}

function lottie(stage: Stage, moving: boolean, failed?: () => void) {
  const box = stage.host.ownerDocument.createElement('span')
  box.className = 'em-lottie em-loading'
  Promise.all([tgsPlayer(), drawing(stage.meta.id)])
    .then(([player, text]) => {
      if (stage.gone) return
      stage.host.appendChild(box)
      const animation: Animation = player.loadAnimation({ container: box, renderer: 'svg', loop: moving, autoplay: moving, animationData: JSON.parse(text) })
      stage.undo.push(() => animation.destroy())
      reveal(stage, box)
    })
    .catch(() => {
      box.remove()
      if (!stage.gone) failed?.()
    })
}
