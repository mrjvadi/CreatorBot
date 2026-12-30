import type { ReactNode } from 'react'
import { AlertTriangle, ArrowLeft, Check, CircleSlash, Clock, Hourglass, Minus, Pause, Play, RotateCcw, X, XCircle } from 'lucide-react'
import type { ItemState, MigrationState, RolloutCounts, RolloutKind, RolloutState, Rollout } from '../../api'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { StatusChip, type Tone } from '../../ui'

// Words and tones for the upgrade path (docs: design-system/.../pages/operator-versions.md §2.5).
// Tones follow the glossary in rules/22-bot-ux.md §10: green ok, yellow warn,
// orange orange, red danger, grey neutral. «رد شد» is red/rejected there, so
// a skipped item says «کنار گذاشته شد», never that.

type Look = { tone: Tone; label: string; icon: typeof Check }

export const ITEM: Record<ItemState, Look> = {
  pending: { tone: 'neutral', label: 'Queued', icon: Clock },
  upgrading: { tone: 'warn', label: 'Updating', icon: Hourglass },
  done: { tone: 'ok', label: 'Done', icon: Check },
  rolled_back: { tone: 'orange', label: 'Rolled back', icon: RotateCcw },
  failed: { tone: 'danger', label: 'Failed', icon: XCircle },
  skipped: { tone: 'neutral', label: 'Set aside', icon: CircleSlash },
}

export function ItemChip({ s }: { s: string }) {
  const { t } = useT()
  const x = ITEM[s as ItemState]
  if (!x) return <StatusChip tone="neutral">{t('Unknown status')}</StatusChip>
  return <StatusChip tone={x.tone} icon={x.icon}>{t(x.label)}</StatusChip>
}

export function rolloutLook(state: string, pausedBy?: string): Look {
  switch (state as RolloutState) {
    case 'running': return { tone: 'ok', label: 'Running', icon: Play }
    case 'paused': return pausedBy === 'failure' ? { tone: 'orange', label: 'Paused by a failure', icon: AlertTriangle } : { tone: 'warn', label: 'Paused', icon: Pause }
    case 'completed': return { tone: 'ok', label: 'Done', icon: Check }
    case 'aborted': return { tone: 'neutral', label: 'Cancelled', icon: X }
    case 'stopped': return { tone: 'danger', label: 'Ended with errors', icon: XCircle }
    default: return { tone: 'neutral', label: 'Unknown status', icon: Minus }
  }
}

export function RolloutChip({ r }: { r: Pick<Rollout, 'state' | 'paused_by'> }) {
  const { t } = useT()
  const x = rolloutLook(r.state, r.paused_by)
  return <StatusChip tone={x.tone} icon={x.icon}>{t(x.label)}</StatusChip>
}

export const MIGRATION: Record<string, Look> = {
  pending: { tone: 'neutral', label: 'Queued', icon: Clock },
  running: { tone: 'warn', label: 'Running', icon: Hourglass },
  succeeded: { tone: 'ok', label: 'Done', icon: Check },
  failed: { tone: 'danger', label: 'Failed', icon: XCircle },
}

export function MigrationChip({ m }: { m?: MigrationState }) {
  const { t } = useT()
  if (!m) return <span className="muted small">{t('Not needed')}</span>
  const x = MIGRATION[m]
  if (!x) return <StatusChip tone="neutral">{t('Unknown status')}</StatusChip>
  return <StatusChip tone={x.tone} icon={x.icon}>{t(x.label)}</StatusChip>
}

export const KIND_LABEL: Record<RolloutKind, string> = { fleet: 'All bots', single: 'One bot', renewal: 'Renewal', rollback: 'Rollback', fix: 'Bug fix (automatic)' }

// Every reason is a closed word; each has one sentence (English key, Persian
// in i18n-versions.ts). An unknown one gets the generic sentence — the raw
// word is never shown.
const REASONS: Record<string, string> = {
  // agent
  unhealthy: 'The new version did not become healthy in time',
  unstable: 'The new version became healthy, then failed during the check',
  crash_loop: 'The new version kept stopping',
  config_invalid: 'The new version rejected this bot’s settings',
  unsupported: 'The new version cannot serve this bot',
  start_failed: 'The new version could not be started',
  stop_failed: 'The old version would not stop; nothing was changed',
  image_not_present: 'The image is not on the server',
  rollback_unhealthy: 'The previous version is not healthy after going back; the bot may be down',
  previous_lost: 'The previous version was lost; the bot may be down',
  instance_gone: 'The bot was removed meanwhile',
  // creator
  already_current: 'It already runs this version',
  not_running: 'The bot is stopped, so it is not started by an update',
  instance_removed: 'The bot was removed',
  aborted: 'The update was cancelled',
  superseded: 'It moved to a newer version meanwhile',
  waiting_server: 'Waiting for the server (its last report is old)',
  waiting_image: 'Waiting for the image to reach the server',
  waiting_migration: 'Waiting for the database migration',
  auto_fixes_off: 'Waiting: automatic installation is off',
  agent_silent: 'The server did not answer',
  server_unreachable: 'The server cannot be reached',
  image_not_on_server: 'The image is not on the server',
  migration_failed: 'The database migration failed on the server',
  refused: 'The server refused the command',
  // refusals of a request
  rollout_active: 'An update of this product is already in progress. Finish or cancel it first.',
  nothing_to_upgrade: 'There is no bot to update',
  version_not_released: 'This version is not released yet',
  wrong_product: 'This version belongs to another product',
  downgrade_refused: 'The target version is older than the one running',
  rollback_floor: 'The database has moved past what the target version can read; going back would break the bot',
  no_previous_version: 'This bot was never updated, so there is nothing to go back to',
  instance_upgrading: 'This bot is being updated right now',
  instance_not_running: 'The bot is stopped or removed',
  rollout_finished: 'This update has already ended',
  rollout_not_paused: 'This update is not paused',
  migration_not_ready: 'The database migration has not succeeded on every server yet, so this version cannot be released or linked to a plan',
  bad_batch: 'The batch size must be between 1 and 50',
  same_version: 'The two versions are the same',
}
const GENERIC = 'The reason is not known; check the agent log.'

export function reasonText(t: (k: string) => string, reason?: string): string {
  if (!reason) return ''
  return t(REASONS[reason] ?? GENERIC)
}

export const PHASE: Record<string, string> = {
  stopping: 'Stopping the old version…',
  starting: 'Starting the new version…',
  verifying: 'Checking health…',
  committing: 'Settling…',
  rolling_back: 'Going back…',
}

// Segments in the order they read: good first, then what needs attention.
const SEGS: { key: keyof RolloutCounts; item: ItemState }[] = [
  { key: 'done', item: 'done' },
  { key: 'upgrading', item: 'upgrading' },
  { key: 'rolled_back', item: 'rolled_back' },
  { key: 'failed', item: 'failed' },
  { key: 'skipped', item: 'skipped' },
  { key: 'pending', item: 'pending' },
]

// Progress: one segmented bar plus a written legend, so the counts are never
// only colour. «Processed» = everything that reached a final state.
export function Progress({ c }: { c: RolloutCounts }): ReactNode {
  const { t } = useT()
  const total = Math.max(c.total, 0)
  const processed = c.done + c.rolled_back + c.failed + c.skipped
  return (
    <div className="vr-progress">
      <div className="vr-bar" role="progressbar" aria-valuemin={0} aria-valuemax={total} aria-valuenow={Math.min(processed, total)} aria-label={t('{done} of {total} bots processed', { done: n(processed), total: n(total) })}>
        {SEGS.map((s) => (c[s.key] > 0 && total > 0 ? <span key={s.key} className={'vr-seg vr-seg-' + s.item} style={{ width: `${(100 * c[s.key]) / total}%` }} /> : null))}
      </div>
      <ul className="vr-legend">
        {SEGS.filter((s) => c[s.key] > 0).map((s) => {
          const x = ITEM[s.item]
          return (
            <li key={s.key}>
              <StatusChip tone={x.tone} icon={x.icon}>{t(x.label)} <bdi>{n(c[s.key])}</bdi></StatusChip>
            </li>
          )
        })}
        {total === 0 && <li className="muted small">{t('No bots matched')}</li>}
      </ul>
    </div>
  )
}

// Old → new in reading order: Persian puts the old version on the right and points the arrow left.
export function VersionRange({ from, to, plain }: { from?: string; to: string; plain?: boolean }) {
  return (
    <span className="vr-range">
      {from && <>{plain ? <span>{from}</span> : <bdi dir="ltr" className="mono">{from}</bdi>}<ArrowLeft className="flip-ltr" aria-hidden /></>}
      <bdi dir="ltr" className="mono">{to}</bdi>
    </span>
  )
}
