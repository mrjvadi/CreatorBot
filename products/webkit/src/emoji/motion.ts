import { useEffect, useState, type RefObject } from 'react'

/** Whether the element is near the screen. */
export function useInView(ref: RefObject<Element | null>): boolean {
  const [seen, setSeen] = useState(false)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const watch = new IntersectionObserver(([entry]) => setSeen(!!entry?.isIntersecting), { rootMargin: '120px' })
    watch.observe(el)
    return () => watch.disconnect()
  }, [ref])
  return seen
}
