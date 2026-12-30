import { MAX_TEXT, type Draft } from './types'

const newKey = () => Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('')

export const emptyDraft = (): Draft => ({
  kind: 'text', text: '', parseHTML: false, code: '', audience: 'all',
  buttonTitle: '', buttonURL: '', pin: false, autoDelete: 0, key: newKey(),
})

/** Only a text and a copied message can carry a button. */
export const takesButton = (d: Draft) => d.kind === 'text' || d.kind === 'copy'
/** A copy or a forward waits for the admin's message in Telegram. */
export const waits = (d: Draft) => d.kind === 'copy' || d.kind === 'forward'
export const buttonOK = (d: Draft) => !takesButton(d) || (d.buttonTitle.trim() === '') === (d.buttonURL.trim() === '')

export function complete(d: Draft): boolean {
  if (!buttonOK(d)) return false
  if (d.kind === 'text') return d.text.trim().length > 0 && d.text.length <= MAX_TEXT
  return d.kind !== 'code' || d.code !== ''
}

/** What is sent: trimmed, without a button the kind cannot carry. */
export const clean = (d: Draft): Draft => ({
  ...d,
  text: d.text.trim(),
  buttonTitle: takesButton(d) ? d.buttonTitle.trim() : '',
  buttonURL: takesButton(d) ? d.buttonURL.trim() : '',
})

/** After an accepted send: the words are cleared, the choices stay. */
export const sent = (d: Draft): Draft => ({ ...d, text: d.kind === 'text' ? '' : d.text, code: '', key: newKey() })
