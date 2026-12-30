import type { Tone } from '../../../ui'

// Fixed words of monitord and creator, as the sentences the panel translates.
// A word not listed is shown as it came.

export const STATES: Record<string, [string, Tone]> = {
  running: ['Running', 'ok'],
  failed: ['Broken', 'danger'],
  stopped: ['Switched off', 'neutral'],
  starting: ['Coming up', 'info'],
  restarting: ['Restarting', 'warn'],
  exited: ['Exited', 'danger'],
  down: ['No health answer', 'danger'],
  missing: ['Container not found', 'danger'],
  gone: ['Gone', 'neutral'],
}

export const ALERTS: Record<string, string> = {
  agent: 'Server {server} is silent',
  service: 'Service {name} is not working',
  failed: 'A bot has failed: {name}',
  restart: '{name} keeps restarting ({count} times)',
  error: 'New error in {source}: {message}',
  spike: 'Errors are rising in {source}: {message}',
  disk: 'Server {server} disk is filling up ({free} GB free)',
  memory: 'Server {server} is low on memory ({free} MB free)',
  edge: 'Edge server {name} is not answering',
  edge_key: 'A tunnel key was replaced {name}',
  edge_cert: 'The certificate of {host} ends on {date} and is not being renewed',
  edge_dns: 'DNS record {name} ({type}): remove {remove}, add {add}',
  edge_exit: 'Bots without an outgoing server: {count}',
  edge_inbox: '{name}: {host} has not taken a payment message since {time}',
  edge_lost: '{name}: a payment message for {host} was given up ({time})',
  edge_full: '{name}: a payment message for {host} could not be kept ({time})',
}

export const SWITCHES: Record<string, string> = {
  monitoring: 'Monitoring and alerts',
  logs: 'Reading error logs',
  digest: 'Daily summary',
  bot: 'Commands in the group',
  check: 'The /check command',
  test: 'Test button in the group',
  restart: 'Restart button in the group',
  'alert.agent': 'Alert: silent server',
  'alert.service': 'Alert: central service down',
  'alert.failed': 'Alert: failed bot',
  'alert.restart': 'Alert: restart loop',
  'alert.error': 'Alert: new error',
  'alert.spike': 'Alert: error spike',
  'alert.disk': 'Alert: disk space',
  'alert.memory': 'Alert: memory',
  'alert.edge': 'Alert: edge server',
  'alert.edge_key': 'Alert: tunnel key changed',
  'alert.edge_cert': 'Alert: certificate ending',
  'alert.edge_dns': 'Alert: DNS record',
  'alert.edge_exit': 'Alert: bots without an exit',
  'alert.edge_inbox': 'Alert: payment messages waiting',
  'alert.edge_lost': 'Alert: payment message given up',
  'alert.edge_full': 'Alert: payment message not kept',
}

export const STEPS: Record<string, string> = {
  container: 'Container',
  health: 'Health address',
  telegram: 'Telegram token',
  updates: 'Message delivery',
  database: 'Database',
  activity: 'Recent activity',
}

export const RESULTS: Record<string, [string, Tone]> = {
  ok: ['Fine', 'ok'],
  bad: ['Problem', 'danger'],
  unknown: ['Unknown', 'neutral'],
}

export const CODES: Record<string, string> = {
  stopped: 'The owner or the platform stopped it',
  starting: 'It is not up yet',
  failed: 'The server reports it failed',
  no_report: 'No recent report from the server',
  unreachable: 'No answer',
  bad_token: 'Telegram refuses the token',
  polling: 'It receives messages without a webhook; this is normal',
  delivery: 'Telegram cannot deliver messages',
  backlog: 'Messages are piling up',
  no_source: 'Nothing reports this yet',
  no_token: 'No token is stored',
}

const VERBS: Record<string, string> = {
  '/status': 'Asked for status', '/errors': 'Asked for errors', '/check': 'Checked a person', '/bot': 'Looked up a bot', '/forget': 'Asked to forget a service',
  '/start': 'Opened the help', '/help': 'Opened the help',
  'button s': 'Marked an alert as seen', 'button d': 'Opened alert details', 'button e': 'Opened an error', 'button b': 'Opened a bot’s errors',
  'button m': 'Asked to mute', 'button r': 'Asked to resolve', 'button f': 'Asked to forget', 'button t': 'Tested a bot', 'button w': 'Asked to restart',
  'button ym': 'Muted an alert', 'button yr': 'Resolved an error', 'button yf': 'Forgot a service', 'button yw': 'Restarted a bot', 'button x': 'Backed out',
}
export const verb = (action: string) => VERBS[action] ?? action

// Why the agent says a bot failed (agentmanager and the upgrade contract).
const REASONS: Record<string, string> = {
  config_invalid: 'Its settings were not accepted',
  unsupported: 'This server cannot run this product or version',
  crash_loop: 'It keeps closing',
  unhealthy: 'It does not pass its health check',
  dead: 'Its container died',
  paused: 'It is held paused',
  reconfigure_failed: 'The new settings could not be applied',
  unstable: 'It did not stay up after the upgrade',
  start_failed: 'It did not start',
  stop_failed: 'It did not stop',
  image_not_present: 'The server does not have this version',
  rollback_unhealthy: 'It is unhealthy even after rolling back',
  previous_lost: 'The previous version is lost',
  instance_gone: 'It is not found on the server',
  killed: 'It was killed',
}

export function reason(t: (key: string, args?: Record<string, string>) => string, code: string) {
  const exit = /^exit_code_(\d+)$/.exec(code)
  if (exit) return t('It closed with error code {code}', { code: exit[1]! })
  return t(REASONS[code] ?? 'The reason is not a known one')
}

// Every switch is in exactly one group: a new alert kind joins the alerts, any
// other new key the collection.
const GROUP_BOT = ['bot', 'check', 'test', 'restart']
export const SWITCH_GROUPS: [string, (key: string) => boolean][] = [
  ['Collecting', (k) => !GROUP_BOT.includes(k) && !k.startsWith('alert.')],
  ['Group bot', (k) => GROUP_BOT.includes(k)],
  ['Which alerts', (k) => k.startsWith('alert.')],
]

// The thresholds are monitord's (monitor/internal/alert).
export const HINTS: Record<string, string> = {
  monitoring: 'Off: nothing is checked and no alert is sent',
  logs: 'Collects the errors services and bots log',
  digest: 'Sent to the group every day at 9',
  bot: 'Commands and buttons of the monitoring bot',
  check: 'One person’s bots, by reply or id',
  test: 'On each bot’s card',
  restart: 'On each bot’s card, with a confirmation',
  'alert.agent': 'A server has not reported for over 1 minute',
  'alert.service': 'A central service has not answered for over 1 minute',
  'alert.failed': 'A customer’s bot is not running',
  'alert.restart': 'Restarted 3 times in 10 minutes',
  'alert.error': 'An error not seen before',
  'alert.spike': 'At least 20 in 5 minutes and 5 times the usual',
  'alert.disk': 'Less than 10% or 3 GB of disk free',
  'alert.memory': 'Less than 10% of memory free',
  'alert.edge': 'An edge server stopped answering',
  'alert.edge_key': 'Kept open for a day',
  'alert.edge_cert': 'Less than 14 days left',
  'alert.edge_dns': 'A record of the edge servers is wrong or missing',
  'alert.edge_exit': 'Their requests to panels are waiting',
  'alert.edge_inbox': 'Waiting for more than 15 minutes',
  'alert.edge_lost': 'Not delivered in 72 hours',
  'alert.edge_full': 'The edge’s mailbox is full or flooded',
}
