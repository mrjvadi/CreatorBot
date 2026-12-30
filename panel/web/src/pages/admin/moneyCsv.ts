// Client-side CSV of the rows already on screen (no new API call).
// A leading BOM lets Excel read Persian; cells that start with = + - @ are
// prefixed with a quote so a spreadsheet never runs them as a formula.
function cell(v: string | number | undefined | null): string {
  let s = v === undefined || v === null ? '' : String(v)
  if (/^[=+@-]/.test(s) && Number.isNaN(Number(s))) s = "'" + s
  return /[",\n\r]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s
}

export function downloadCsv(name: string, header: string[], rows: (string | number | undefined | null)[][]): void {
  const text = '﻿' + [header, ...rows].map((r) => r.map(cell).join(',')).join('\r\n')
  const url = URL.createObjectURL(new Blob([text], { type: 'text/csv;charset=utf-8' }))
  const a = document.createElement('a')
  a.href = url
  a.download = name + '-' + new Date().toISOString().slice(0, 10) + '.csv'
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

export const tonOf = (minor: number | string): number => Number(minor) / 1e9
