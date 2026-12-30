// Draws a parsed text as React elements. Nothing here takes markup, and a link
// is a button that shows its address instead of going there.

import { useState, type ReactNode } from 'react'
import { EmojiArt } from '../../emoji/EmojiArt'
import { useT } from '../../i18n'
import type { NodeData, VarDecl } from '../api'

type Props = { nodes: NodeData[]; vars: VarDecl[]; editing: boolean; onLink: (address: string) => void }

export function Tree(props: Props): ReactNode {
  return props.nodes.map((node, i) => <Piece key={i} node={node} {...props} />)
}

function Piece({ node, ...props }: Props & { node: NodeData }): ReactNode {
  const { t } = useT()
  const inner = node.children ? <Tree {...props} nodes={node.children} /> : null
  if (node.type === 'text') return node.text
  if (node.type === 'emoji') return <EmojiArt inline emoji={{ id: node.name ?? '', alt: node.text }} />
  if (node.type === 'key') return <span className="bt-var" title={t('Live value from a service')}>{node.text}</span>
  if (node.type === 'var') {
    if (!props.editing) return <bdi>{node.text}</bdi>
    const label = props.vars.find((v) => v.name === node.name)?.label ?? node.name ?? ''
    return <bdi className="bt-var" title={label}>{node.text || `‹${label}›`}</bdi>
  }
  switch (node.tag) {
    case 'b':
      return <strong>{inner}</strong>
    case 'i':
      return <em>{inner}</em>
    case 'u':
      return <u>{inner}</u>
    case 's':
      return <s>{inner}</s>
    case 'code':
      return <code>{inner}</code>
    case 'pre':
      return <pre dir="auto">{inner}</pre>
    case 'blockquote':
      return <blockquote>{inner}</blockquote>
    case 'spoiler':
      return <Spoiler>{inner}</Spoiler>
    case 'a':
      return (
        <>
          <button type="button" className="bt-link" title={node.host} onClick={(e) => { e.stopPropagation(); props.onLink(node.href ?? '') }}>
            {inner}
          </button>
          {props.editing && <span className="bt-host ltr">{node.host}</span>}
        </>
      )
    default:
      return inner
  }
}

function Spoiler({ children }: { children: ReactNode }) {
  const { t } = useT()
  const [open, setOpen] = useState(false)
  if (open) return <span>{children}</span>
  return (
    <button type="button" className="bt-spoiler" aria-label={t('Show the hidden text')} onClick={(e) => { e.stopPropagation(); setOpen(true) }}>
      <span aria-hidden>{children}</span>
    </button>
  )
}
