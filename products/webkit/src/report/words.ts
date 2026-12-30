// The sentences for the states, reasons and sections the server names.

import type { RunState } from './api'

export const STATES: Record<RunState, { label: string; tone: string }> = {
  running: { label: 'Report running', tone: ' ok' },
  waiting: { label: 'Not started yet', tone: '' },
  ended: { label: 'Report ended', tone: '' },
}

export const REASONS: Record<string, string> = {
  members: 'The member limit was reached',
  viewers: 'The viewer limit was reached',
  time: 'The time is over',
  manual: 'Switched off by hand',
  removed: 'No longer exists',
  sends: 'All sends were made',
  restarted: 'Started again',
}

export const SECTIONS: Record<string, string> = {
  times: 'Start and end times',
  viewers: 'Views',
  members: 'Members gained',
  remaining: 'Left until the limit',
  left: 'Leaves',
  users: 'List of people',
  usertimes: 'Join and leave times of each person',
  chart: 'Daily chart',
}

export const POST_STATES: Record<string, { label: string; tone: string }> = {
  live: { label: 'On the channel', tone: ' ok' },
  finished: { label: 'Finished', tone: '' },
  manual: { label: 'Stopped by hand', tone: '' },
  not_sent: { label: 'Not sent', tone: ' warn' },
  bot_left: { label: 'Bot is out of the channel', tone: ' warn' },
}
