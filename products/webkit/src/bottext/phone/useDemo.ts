// The demo's state: the chat, the "typing…" pause and the passing notice.

import { useCallback, useEffect, useRef, useState } from 'react'
import type { View } from '../api'
import { goBack, start, type Chat } from '../chat'

const TYPING_MS = 450
const NOTICE_MS = 3500

function reducedMotion(): boolean {
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

export function useDemo(view: View) {
  const [chat, setChat] = useState<Chat>(() => start(view))
  const [typing, setTyping] = useState(false)
  const [notice, setNotice] = useState('')
  const timers = useRef<number[]>([])
  useEffect(() => () => timers.current.forEach((x) => window.clearTimeout(x)), [])

  const move = useCallback((next: (c: Chat) => Chat) => {
    setNotice('')
    if (reducedMotion()) return setChat(next)
    setTyping(true)
    timers.current.push(
      window.setTimeout(() => {
        setTyping(false)
        setChat(next)
      }, TYPING_MS),
    )
  }, [])

  const say = useCallback((text: string) => {
    setNotice(text)
    timers.current.push(window.setTimeout(() => setNotice(''), NOTICE_MS))
  }, [])

  return {
    chat,
    typing,
    notice,
    move,
    say,
    back: () => setChat(goBack),
    restart: () => move(() => start(view)),
    open: (next: (c: Chat) => Chat) => setChat(next),
  }
}
