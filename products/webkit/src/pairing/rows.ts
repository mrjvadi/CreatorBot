// The owner's own bots matched with their pairings on this bot.
import type { Pairing } from './connect'
import type { HubBot, Pair, SelfInfo } from './types'

export type PairedRow = {
  key: string
  /** The owner's bot in the hub; null for a pairing whose bot is no longer in the list. */
  bot: HubBot | null
  /** The other bot's bus address, when it could be read. */
  address: string | null
  pair: Pair | null
}

export type PairedBots = { rows: PairedRow[]; mine: SelfInfo }

async function addressOf(pairing: Pairing, bot: HubBot): Promise<string | null> {
  try {
    return (await pairing.hub.self(bot.instance)).address
  } catch {
    return null
  }
}

/**
 * The owner's bots of `products` (other than this one) with their pairing on
 * this bot, matched by bus address. Pairings where this bot is the provider
 * only; pairings the bot holds as a consumer are not bots to connect here.
 */
export async function loadPairedBots(pairing: Pairing, o: { instance: string; botUsername: string; products: ReadonlySet<string> }): Promise<PairedBots> {
  const [self, pairs, all] = await Promise.all([pairing.links.self(), pairing.links.list(), pairing.hub.bots()])
  const bots = all.filter((b) => o.products.has(b.product) && b.instance !== o.instance)
  const addresses = await Promise.all(bots.map((b) => addressOf(pairing, b)))
  const provided = pairs.filter((p) => p.role === 'provider')
  const byAddress = new Map(provided.map((p) => [p.address, p]))
  const rows: PairedRow[] = bots.map((bot, i) => {
    const address = addresses[i] ?? null
    return { key: bot.instance, bot, address, pair: address ? (byAddress.get(address) ?? null) : null }
  })
  const shown = new Set(rows.map((r) => r.address))
  for (const p of provided) if (!shown.has(p.address)) rows.push({ key: p.address, bot: null, address: p.address, pair: p })
  // The bus may not know the bot's @username yet; the panel does.
  return { rows, mine: { ...self, username: self.username || o.botUsername } }
}
