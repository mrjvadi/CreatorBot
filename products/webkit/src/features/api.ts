// The /api/features wire types (products/kit/features) and the calls on them.

import type { Call } from '../api'

export type Feature = { key: string; group: string; fa: string; help_fa: string; default: boolean; on: boolean; parent?: string; warn?: string }

// lang is the panel's language; a product with catalogues answers in it.
export function createFeaturesApi(call: Call, lang = '') {
  const query = lang ? `?lang=${encodeURIComponent(lang)}` : ''
  return {
    list: () => call<{ items: Feature[] }>('GET', `api/features${query}`).then((r) => r.items ?? []),
    set: (key: string, on: boolean) => call<{ items: Feature[] }>('PUT', `api/features/${encodeURIComponent(key)}${query}`, { value: on ? '1' : '0' }).then((r) => r.items ?? []),
  }
}
