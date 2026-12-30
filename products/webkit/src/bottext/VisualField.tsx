// The text as the owner sees it: styles look like styles and each value is one
// chip with its name.

import { useEffect, useImperativeHandle, useLayoutEffect, useRef, type Ref } from 'react'
import { Editor, type Options } from './rich/editor'

export type VisualHandle = Pick<Editor, 'toggle' | 'insertValue' | 'insertEmoji'>

type Props = Options & { value: string; label: string; invalid: boolean; describedBy?: string; handle: Ref<VisualHandle> }

export function VisualField({ value, label, invalid, describedBy, handle, ...options }: Props) {
  const root = useRef<HTMLDivElement>(null)
  const editor = useRef<Editor>(null)
  const latest = useRef(options)
  latest.current = options

  useLayoutEffect(() => {
    editor.current = new Editor(root.current!, value, {
      chips: (kind, name) => latest.current.chips(kind, name),
      known: (name) => latest.current.known(name),
      onChange: (s) => latest.current.onChange(s),
      onActive: (t) => latest.current.onActive(t),
    })
    return () => editor.current?.destroy()
    // Made once; later values arrive through set().
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  useEffect(() => editor.current?.set(value), [value])
  useImperativeHandle(handle, () => ({
    toggle: (tag, href) => editor.current?.toggle(tag, href),
    insertValue: (kind, name) => editor.current?.insertValue(kind, name),
    insertEmoji: (id, alt) => editor.current?.insertEmoji(id, alt),
  }))

  return (
    <div
      ref={root}
      className="bt-visual"
      // One direction for the field; each line then follows its first letter, as in Telegram.
      dir={/[\u0600-\u06FF]/.test(value) ? 'rtl' : 'ltr'}
      role="textbox"
      aria-multiline="true"
      aria-label={label}
      aria-invalid={invalid}
      aria-describedby={describedBy}
      contentEditable
      suppressContentEditableWarning
      spellCheck={false}
    />
  )
}
