// Copy a text, download a CSV: the two things a page does with data it shows.

import { useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { useT } from '../i18n'
import { useToast } from './toast'

/** CopyButton copies text and says so. Works without the async clipboard API (plain http panels). */
export function CopyButton({ text, label, icon = true, className = 'secondary' }: { text: string; label?: string; icon?: boolean; className?: string }) {
  const { t } = useT()
  const toast = useToast()
  const [done, setDone] = useState(false)
  async function copy() {
    try {
      if (navigator.clipboard?.writeText) await navigator.clipboard.writeText(text)
      else {
        const ta = document.createElement('textarea')
        ta.value = text
        document.body.appendChild(ta)
        ta.select()
        document.execCommand('copy')
        ta.remove()
      }
      setDone(true)
      window.setTimeout(() => setDone(false), 1500)
      toast('ok', t('Copied'))
    } catch {
      toast('error', t('Could not copy'))
    }
  }
  return (
    <button type="button" className={className} onClick={copy} title={label ?? t('Copy')} aria-label={label ?? t('Copy')}>
      {icon && (done ? <Check /> : <Copy />)} {label}
    </button>
  )
}

/** Download rows as a UTF-8 CSV file (client side only; no request). */
export function downloadCsv(name: string, head: string[], rows: (string | number)[][]) {
  const esc = (v: string | number) => {
    const s = String(v)
    return /[",\n]/.test(s) ? '"' + s.replaceAll('"', '""') + '"' : s
  }
  const text = '\uFEFF' + [head, ...rows].map((r) => r.map(esc).join(',')).join('\n')
  const url = URL.createObjectURL(new Blob([text], { type: 'text/csv;charset=utf-8' }))
  const a = document.createElement('a')
  a.href = url
  a.download = name
  a.click()
  URL.revokeObjectURL(url)
}
