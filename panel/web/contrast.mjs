// Contrast check of the token pairs in src/styles/tokens.css. Run: node scripts-contrast.mjs
import { readFileSync } from 'node:fs'
const css = readFileSync(new URL('./src/styles/tokens.css', import.meta.url), 'utf8')
function block(re) { return css.match(re)[1] }
function vars(b) { const o = {}; for (const m of b.matchAll(/--([\w-]+):\s*([^;]+);/g)) o[m[1]] = m[2].trim(); return o }
const base = vars(block(/:root \{([\s\S]*?)\n\}/))
function theme(name) {
  const match = css.match(new RegExp(`:root\\[data-theme='${name}'\\] \\{([\\s\\S]*?)\\n\\}`))
  return { ...base, ...vars(match?.[1] ?? '') }
}
const light = theme('light')
const dark = theme('dark')
function rgba(v, bgHex) {
  v = v.trim()
  let m = v.match(/^#([0-9a-f]{6})$/i)
  if (m) return [0, 2, 4].map((i) => parseInt(m[1].slice(i, i + 2), 16))
  m = v.match(/rgba\((\d+),\s*(\d+),\s*(\d+),\s*([\d.]+)\)/)
  const bg = rgba(bgHex)
  const a = +m[4]
  return [1, 2, 3].map((i, k) => Math.round(+m[i] * a + bg[k] * (1 - a)))
}
const lum = ([r, g, b]) => { const f = (c) => { c /= 255; return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4 }; return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b) }
const ratio = (a, b) => { const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p); return (x + 0.05) / (y + 0.05) }
const pairs = [
  ['text', 'bg'], ['text', 'surface'], ['text-2', 'surface'], ['muted', 'bg'], ['muted', 'surface'], ['muted', 'surface-2'],
  ['accent', 'surface'], ['accent', 'accent-soft'], ['on-accent', 'accent-solid'],
  ['ok', 'ok-soft'], ['warn', 'warn-soft'], ['orange', 'orange-soft'], ['danger', 'danger-soft'], ['info', 'info-soft'],
  ['danger', 'surface'], ['on-danger', 'danger-solid'],
  ['line-strong', 'surface', 3], ['line-strong', 'bg', 3], ['ring', 'surface', 3],
]
let bad = 0
for (const [name, T] of [['light', light], ['dark', dark]]) {
  for (const [fg, bg, min = 4.5] of pairs) {
    const bgc = rgba(T[bg], T.surface)
    const fgc = rgba(T[fg], T[bg].startsWith('rgba') ? T.surface : T[bg])
    const r = ratio(fgc, bgc)
    const ok = r >= min
    if (!ok) bad++
    console.log(`${name.padEnd(5)} ${fg.padEnd(11)} on ${bg.padEnd(12)} ${r.toFixed(2).padStart(5)} (>=${min}) ${ok ? 'ok' : 'FAIL'}`)
  }
}
process.exit(bad ? 1 : 0)
