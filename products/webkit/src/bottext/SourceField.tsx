// A textarea with its {values} marked. The marks are a second copy of the text
// drawn behind a transparent field with the same metrics.

import { useLayoutEffect, useRef, type RefObject } from 'react'
import { tokens } from './edit'

export function SourceField({ field, value, onChange, label, invalid, describedBy }: { field: RefObject<HTMLTextAreaElement | null>; value: string; onChange: (v: string) => void; label: string; invalid: boolean; describedBy?: string }) {
  const marks = useRef<HTMLDivElement>(null)
  // One direction for the field and its marks, or the two drift apart. A text
  // starting with a tag is still a Persian text.
  const dir = /[\u0600-\u06FF]/.test(value) ? 'rtl' : 'ltr'
  useLayoutEffect(() => {
    const el = field.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(el.scrollHeight + 2, 420)}px`
  }, [field, value])
  return (
    <div className="bt-source">
      <div className="bt-marks" dir={dir} aria-hidden ref={marks}>
        {tokens(value).map((x, i) => (x.value ? <mark key={i}>{x.text}</mark> : <span key={i}>{x.text}</span>))}
        {'\n'}
      </div>
      <textarea
        ref={field}
        dir={dir}
        rows={5}
        spellCheck={false}
        value={value}
        aria-label={label}
        aria-invalid={invalid}
        aria-describedby={describedBy}
        onChange={(e) => onChange(e.target.value)}
        onScroll={(e) => marks.current && (marks.current.scrollTop = e.currentTarget.scrollTop)}
      />
    </div>
  )
}
