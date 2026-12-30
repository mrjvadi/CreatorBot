// How states, history lines and deposits are named and coloured.
import { Ban, CheckCircle2, CircleSlash, Clock, Eye, Hourglass, Undo2, type LucideIcon } from 'lucide-react'
import type { DepositStatus, PayEvent, PayState } from './api'

export const STATES: Record<PayState, { label: string; tone: string; icon: LucideIcon }> = {
  open: { label: 'Waiting for payment', tone: '', icon: Hourglass },
  review: { label: 'Receipt needs checking', tone: 'info', icon: Eye },
  held: { label: 'Held for you', tone: 'warn', icon: Clock },
  paid: { label: 'Money received', tone: 'ok', icon: CheckCircle2 },
  failed: { label: 'Closed unpaid', tone: '', icon: CircleSlash },
  rejected: { label: 'Turned down', tone: 'off', icon: Ban },
  refunded: { label: 'Money given back', tone: 'violet', icon: Undo2 },
}

export const DEPOSITS: Record<DepositStatus, { label: string; tone: string }> = {
  matched: { label: 'Paid a payment', tone: 'ok' },
  unmatched: { label: 'No payment found', tone: 'warn' },
  ambiguous: { label: 'Several payments fit', tone: 'warn' },
  ignored: { label: 'Set aside', tone: '' },
}

const EVENTS: Record<string, string> = {
  opened: 'Payment started',
  asked: 'Asked the gateway',
  receipt: 'Receipt sent',
  approved: 'It was approved',
  rejected: 'Rejected by an admin',
  held: 'Held for the owner',
  failed: 'Closed unpaid',
  refunded: 'Money given back',
}

const APPROVED_BY: Record<string, string> = {
  admin: 'Approved by an admin',
  sms: 'Approved by the bank SMS',
  auto: 'Approved automatically',
  gateway: 'Confirmed by the gateway',
  stars: 'Paid with Stars',
  wallet: 'Paid from the wallet',
}

/** The sentence of a history line; a note is never shown raw (it may hold a row number). */
export function eventLabel(e: PayEvent): string {
  if (e.kind === 'approved') {
    if (e.note.startsWith('deposit ')) return 'Approved with a bank SMS you attached'
    return APPROVED_BY[e.note] ?? 'It was approved'
  }
  return EVENTS[e.kind] ?? 'Changed'
}
