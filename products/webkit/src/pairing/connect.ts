// Connecting a bot is done by the OWNER'S BROWSER; the two bots never talk to
// each other to set a key up:
//   1. ask the other bot who it is            GET  /bots/<other>/api/links/self
//   2. this bot makes a pairing and a key     POST /api/links
//   3. the key is written to the other bot    PUT  /bots/<other>/api/links/<this address>
//   4. this bot is told the key arrived       POST /api/links/<other address>/connected
// If step 3 or 4 fails the pairing stays "not connected yet": a retry makes a
// fresh key (rotate) and repeats 3 and 4. The key lives in a local variable for
// the length of the call and nowhere else.
import { ApiError, type Call } from '../api'
import { STEPS, type HubBot, type Issued, type Pair, type SelfInfo, type Step } from './types'

/** The pairing exists on this bot but the other bot never got (or never confirmed) the key. */
export class NotDeliveredError extends Error {
  constructor(public cause: unknown) {
    super('not delivered')
  }
}

/** The sentence (a dictionary key) for why writing to the other bot failed. */
export function deliveryProblem(e: unknown): string {
  const err = e instanceof NotDeliveredError ? e.cause : e
  if (err instanceof ApiError) {
    if (err.status === 404 || err.status === 405) return 'This bot version cannot be connected yet. Update it first.'
    if (err.status === 403) return 'You do not have permission to change that bot’s settings.'
    if (err.status === 400) return 'The other bot refused the key.'
    return err.message
  }
  return 'Could not reach the other bot'
}

/** Where the hub is mounted: everything before "/bots/<instance>" in the URL. */
export function hubPrefix(path = window.location.pathname): string {
  const m = path.match(/^(.*?)\/bots\/[^/]+/)
  return m ? (m[1] ?? '') : ''
}

const enc = encodeURIComponent

/** The pairing calls of one bot, bound to its `call`. */
export function createPairing(call: Call) {
  const other = (instance: string, rest: string) => `${hubPrefix()}/bots/${enc(instance)}/api/${rest}`
  const links = {
    self: () => call<SelfInfo>('GET', 'api/links/self'),
    list: () => call<{ items: Pair[] }>('GET', 'api/links').then((r) => r.items),
    create: (body: { address: string; product: string; username: string; label: string }) => call<Issued>('POST', 'api/links', body),
    rotate: (address: string) => call<Issued>('POST', `api/links/${enc(address)}/rotate`),
    confirm: (address: string) => call<{ link: Pair }>('POST', `api/links/${enc(address)}/connected`).then((r) => r.link),
    remove: (address: string) => call<{ ok: boolean }>('DELETE', `api/links/${enc(address)}`),
  }
  const hub = {
    bots: () => call<HubBot[]>('GET', `${hubPrefix()}/api/bots`),
    self: (instance: string) => call<SelfInfo>('GET', other(instance, 'links/self')),
    /** Gives the other bot the key it needs to answer this bot. */
    putKey: (instance: string, mine: SelfInfo, label: string, issued: Pick<Issued, 'key_id' | 'key'>) =>
      call<unknown>('PUT', other(instance, `links/${enc(mine.address)}`), { product: mine.product, username: mine.username, label, key_id: issued.key_id, key: issued.key }),
    removeMine: (instance: string, mineAddress: string) => call<unknown>('DELETE', other(instance, `links/${enc(mineAddress)}`)),
  }

  async function deliver(instance: string, mine: SelfInfo, label: string, address: string, issued: Issued, onStep?: (s: Step) => void): Promise<Pair> {
    onStep?.('send')
    try {
      await hub.putKey(instance, mine, label, issued)
    } catch (e) {
      throw new NotDeliveredError(e)
    }
    onStep?.('confirm')
    return links.confirm(address)
  }

  return {
    links,
    hub,
    async connect(bot: HubBot, mine: SelfInfo, onStep?: (s: Step) => void): Promise<Pair> {
      onStep?.('identify')
      const peer = await hub.self(bot.instance)
      onStep?.('create')
      const issued = await links.create({ address: peer.address, product: peer.product, username: peer.username, label: bot.title })
      return deliver(bot.instance, mine, bot.title, peer.address, issued, onStep)
    },
    /** Second attempt for a pairing whose key never arrived: a fresh key, same steps 3 and 4. */
    async retry(bot: HubBot, pair: Pair, mine: SelfInfo, onStep?: (s: Step) => void): Promise<Pair> {
      onStep?.('create')
      const issued = await links.rotate(pair.address)
      return deliver(bot.instance, mine, bot.title, pair.address, issued, onStep)
    },
    /** Removes the pairing here, then tells the other bot. Returns false when the other bot could not be told. */
    async disconnect(pair: Pair, instance: string | null, mineAddress: string): Promise<boolean> {
      await links.remove(pair.address)
      if (!instance) return false
      try {
        await hub.removeMine(instance, mineAddress)
        return true
      } catch {
        return false
      }
    },
  }
}

export type Pairing = ReturnType<typeof createPairing>

export { STEPS }
