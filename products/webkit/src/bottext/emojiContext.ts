// The call the emoji picker uses, present only where the product offers custom
// emoji; every editor of the page reads it from here.

import { createContext, useContext } from 'react'
import type { Call } from '../api'

export const EmojiCall = createContext<Call | null>(null)

export const useEmojiCall = () => useContext(EmojiCall)
