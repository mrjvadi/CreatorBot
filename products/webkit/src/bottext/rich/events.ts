// The browser events of the editor.

import type { Editor } from './editor'
import { fromTree, replace, toTree } from './model'
import { parse, serialize } from './source'

/** Our own clipboard type: the source of what was copied. */
const OWN = 'application/x-bottext'
const FORMATS: Record<string, string> = { formatBold: 'b', formatItalic: 'i', formatUnderline: 'u', formatStrikeThrough: 's' }
const SHORTCUTS: Record<string, string> = { KeyB: 'b', KeyI: 'i', KeyU: 'u' }

function beforeInput(editor: Editor, e: InputEvent) {
  const type = e.inputType
  if (type.startsWith('insertComposition') || editor.composing) return
  editor.follow()
  const { start, end } = editor.selection
  let handled = true
  if (type === 'insertParagraph' || type === 'insertLineBreak') editor.insertText('\n')
  else if (type === 'historyUndo') editor.step(-1)
  else if (type === 'historyRedo') editor.step(1)
  else if (FORMATS[type]) editor.toggle(FORMATS[type])
  else if (type.startsWith('delete')) handled = editor.remove(type.includes('Forward'))
  else if (type === 'insertText' && start !== end) editor.insertText(e.data ?? '')
  // Paste and drop have their own handlers; nothing else may add structure.
  else handled = type !== 'insertText' && type !== 'insertReplacementText'
  if (handled) e.preventDefault()
}

function keyDown(editor: Editor, e: KeyboardEvent) {
  if (!(e.ctrlKey || e.metaKey) || e.altKey) return
  const tag = SHORTCUTS[e.code]
  const redo = e.code === 'KeyY' || (e.code === 'KeyZ' && e.shiftKey)
  if (tag) {
    editor.follow()
    editor.toggle(tag)
  } else if (redo) editor.step(1)
  else if (e.code === 'KeyZ') editor.step(-1)
  else return
  e.preventDefault()
}

function copy(editor: Editor, e: ClipboardEvent, cut: boolean) {
  e.preventDefault()
  editor.follow()
  const { start, end } = editor.selection
  if (start === end || !e.clipboardData) return
  const part = editor.atoms.slice(start, end)
  e.clipboardData.setData('text/plain', part.map((a) => (a.chip === 'emoji' ? a.alt : a.chip === 'var' ? `{${a.name}}` : a.chip ? `{{${a.name}}}` : a.c)).join(''))
  e.clipboardData.setData(OWN, serialize(toTree(part)))
  if (cut) editor.change(replace(editor.atoms, editor.selection, []), { start, end: start })
}

/** Only text, or our own format read by our own parser: never the HTML flavour. */
function take(editor: Editor, data: DataTransfer | null) {
  const own = data?.getData(OWN)
  const tree = own ? parse(own) : null
  if (tree) editor.insert(fromTree(tree))
  else editor.insertText(data?.getData('text/plain') ?? '')
}

export function bind(editor: Editor): () => void {
  const root = editor.root
  const stop = new AbortController()
  const on = <K extends keyof HTMLElementEventMap>(type: K, f: (e: HTMLElementEventMap[K]) => void) => root.addEventListener(type, f, { signal: stop.signal })
  on('beforeinput', (e) => beforeInput(editor, e))
  on('input', () => editor.absorb())
  on('keydown', (e) => keyDown(editor, e))
  on('compositionstart', () => (editor.composing = true))
  on('compositionend', () => {
    editor.composing = false
    editor.absorb()
  })
  on('copy', (e) => copy(editor, e, false))
  on('cut', (e) => copy(editor, e, true))
  on('paste', (e) => {
    e.preventDefault()
    editor.follow()
    take(editor, e.clipboardData)
  })
  on('dragstart', (e) => e.preventDefault())
  on('drop', (e) => {
    e.preventDefault()
    const at = root.ownerDocument.caretRangeFromPoint?.(e.clientX, e.clientY)
    if (at) root.ownerDocument.getSelection()?.setBaseAndExtent(at.startContainer, at.startOffset, at.startContainer, at.startOffset)
    editor.follow()
    take(editor, e.dataTransfer)
  })
  root.ownerDocument.addEventListener('selectionchange', () => !editor.composing && editor.follow(), { signal: stop.signal })
  return () => stop.abort()
}
