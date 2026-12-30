// The /api/pay wire types (products/kit/payments/API.md) and the calls on them.
import type { Call } from '../api'

/** What the signed-in admin may do (the product maps its own columns onto these). */
export type PayPerms = { view: boolean; review: boolean; manage: boolean }

export type Field = { name: string; label: string; help: string; kind: 'text' | 'number' | 'switch'; secret: boolean; required: boolean; max: number }

export type Kind = {
  kind: string
  label: string
  note: string
  online: boolean
  currency: string
  min: number
  max: number
  public_address: boolean
  docs: string
  can_test: boolean
  unproven: boolean
  warning: string
  fields: Field[]
}

export type Method = {
  kind: string
  label: string
  note: string
  enabled: boolean
  position: number
  min: number
  max: number
  min_account_days: number
  auto_approve_minutes: number
  version: number
  ready: boolean
  reason: string
  reason_text: string
  problem: string
  values: Record<string, string>
  secrets_set: string[]
  webhook_url: string
  deposit_url: string
}

export type Card = { id: number; number: string; holder: string; bank: string; daily_cap: number; used_today: number; enabled: boolean; shown: boolean }

export type Switches = { pay_online: boolean; pay_sms: boolean; pay_auto_approve: boolean }
export type Overview = { methods: Method[]; kinds: Kind[]; cards: Card[]; switches: Switches; public_url: string }

export type MethodBody = {
  label: string
  enabled: boolean
  min: number
  max: number
  note: string
  min_account_days: number
  auto_approve_minutes: number
  values: Record<string, string>
  clear: string[]
  version: number
}

export type CardBody = { number: string; holder: string; bank: string; daily_cap: number; enabled: boolean }
export type Access = { user_id: number; mode: 'allow' | 'block'; note: string; by: number; at: string }
export type TestResult = { supported: boolean; ok: boolean; message: string }

export type PayState = 'open' | 'review' | 'held' | 'paid' | 'failed' | 'rejected' | 'refunded'

export type Payment = {
  /** Only for the routes: people see `code`. */
  id: number
  code: string
  order: string
  user_id: number
  kind: string
  kind_label: string
  state: PayState
  price: number
  currency: string
  asked: number
  asked_currency: string
  title: string
  reference: string
  receipt_file_id: string
  receipt_kind: '' | 'photo' | 'document'
  card: Card | null
  held_reason: string
  held_text: string
  money_in: boolean
  late: boolean
  lapsed: boolean
  test: boolean
  decided_by: number
  decided_at: string | null
  created_at: string
}

export type PayEvent = { kind: string; actor: number; note: string; at: string }
export type Detail = { payment: Payment; events: PayEvent[]; changed: boolean }

export type DepositStatus = 'matched' | 'unmatched' | 'ambiguous' | 'ignored'
export type Deposit = {
  id: number
  source: string
  amount_rial: number
  bank: string
  sender: string
  body: string
  received_at: string
  status: DepositStatus
  note: string
  note_text: string
  payment_id: number
  payment_code: string
}

export type PaymentQuery = { tab?: string; kind?: string; user_id?: string; code?: string; before?: number; limit?: number }

/** `base` is where the product mounted payhttp.Admin. */
export function createPayApi(call: Call, base = 'api/pay') {
  const query = (q: object) => {
    const p = new URLSearchParams()
    for (const [k, v] of Object.entries(q)) if (v !== undefined && v !== '' && v !== 0) p.set(k, String(v))
    const s = p.toString()
    return s ? '?' + s : ''
  }
  return {
    overview: () => call<Overview>('GET', `${base}/methods`),
    saveMethod: (kind: string, body: MethodBody) => call<Method>('PUT', `${base}/methods/${kind}`, body),
    order: (kinds: string[]) => call<{ ok: boolean }>('POST', `${base}/methods/order`, { kinds }),
    test: (kind: string) => call<TestResult>('POST', `${base}/methods/${kind}/test`),
    access: (kind: string) => call<{ access: Access[] }>('GET', `${base}/methods/${kind}/access`).then((r) => r.access),
    setAccess: (kind: string, user_id: number, mode: Access['mode'] | '', note = '') => call<{ ok: boolean }>('PUT', `${base}/methods/${kind}/access`, { user_id, mode, note }),
    addCard: (body: CardBody) => call<{ id: number }>('POST', `${base}/cards`, body),
    saveCard: (id: number, body: CardBody) => call<{ id: number }>('PUT', `${base}/cards/${id}`, body),
    removeCard: (id: number) => call<{ deleted: boolean }>('DELETE', `${base}/cards/${id}`),
    orderCards: (ids: number[]) => call<{ ok: boolean }>('POST', `${base}/cards/order`, { ids }),
    payments: (q: PaymentQuery) => call<{ payments: Payment[] }>('GET', `${base}/payments${query(q)}`).then((r) => r.payments),
    payment: (id: number) => call<Detail>('GET', `${base}/payments/${id}`),
    decide: (id: number, action: 'approve' | 'reject' | 'ask') => call<Detail>('POST', `${base}/payments/${id}/${action}`),
    deposits: (status: string, before?: number) => call<{ deposits: Deposit[] }>('GET', `${base}/deposits${query({ status, before })}`).then((r) => r.deposits),
    attach: (deposit: number, code: string) => call<Detail>('POST', `${base}/deposits/${deposit}/attach`, { code }),
  }
}

export type PayApi = ReturnType<typeof createPayApi>
