// Follows the person's Telegram theme: each colour it sends becomes a
// --tg-theme-* property (miniapp.css falls back to the kit's tokens), and
// data-theme picks the kit's light or dark palette for the rest.

import { on, post, supports, themeParams, type ThemeParams } from './telegram'

const HEX = /^#[0-9a-f]{6}$/i

function isDark(params: ThemeParams): boolean {
  const bg = params.bg_color
  if (!bg || !HEX.test(bg)) return window.matchMedia('(prefers-color-scheme: dark)').matches
  const [r, g, b] = [1, 3, 5].map((i) => parseInt(bg.slice(i, i + 2), 16))
  return 0.299 * r! + 0.587 * g! + 0.114 * b! < 128
}

function paint(params: ThemeParams) {
  const root = document.documentElement
  root.dataset.theme = isDark(params) ? 'dark' : 'light'
  for (const [name, value] of Object.entries(params)) {
    if (value && HEX.test(value)) root.style.setProperty(`--tg-theme-${name.replaceAll('_', '-')}`, value)
  }
  if (supports('6.1')) post('web_app_set_header_color', { color_key: 'secondary_bg_color' })
  const page = params.secondary_bg_color
  if (page && supports('6.1')) post('web_app_set_background_color', { color: page })
  if (supports('7.10') && params.bg_color) post('web_app_set_bottom_bar_color', { color: params.section_bg_color ?? params.bg_color })
}

export function followTheme() {
  paint(themeParams())
  on('theme_changed', (d) => {
    const next = (d as { theme_params?: ThemeParams }).theme_params
    if (next) paint(next)
  })
}
