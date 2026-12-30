import { useState } from 'react'
import { Bot, RefreshCw, ShieldAlert, ShieldCheck } from 'lucide-react'
import { api, type CampaignReadiness, type ReadinessInfo } from '../api'
import { useT } from '../i18n'
import { n, useLoad } from '../lib'
import { Button, ErrorState, LinkButton, Notice, Skeleton, StatusChip } from '../ui'
import { useApiError } from './customer'
import '../styles/pages/member-bots.css'

// The member bot can count a channel's joins only while one of its pool bots
// is an admin there. Until then the campaign is placed on no bot and spends
// nothing; this shows that state and the least-loaded bots to add.

/** Whether the readiness of a campaign in this state is worth showing. */
export function wantsReadiness(state: string): boolean {
  return state === 'pending' || state === 'active' || state === 'paused' || state === 'exhausted'
}

export function ReadinessChip({ state }: { state?: CampaignReadiness }) {
  const { t } = useT()
  if (state === 'covered') return <StatusChip tone="ok" icon={ShieldCheck}>{t('Member bot is admin')}</StatusChip>
  if (!state) return null
  return <StatusChip tone="warn" icon={ShieldAlert}>{state === 'unchecked' ? t('Member bot not checked yet') : t('Needs a member bot')}</StatusChip>
}

type Ask = (recheck: boolean) => Promise<ReadinessInfo>

/** The advertiser's or operator's list of bots to add, with «Check again». */
export function MemberBotsPanel({ id, admin = false, onState }: { id: number; admin?: boolean; onState?: (s: CampaignReadiness) => void }) {
  const { t } = useT()
  const errText = useApiError()
  const ask: Ask = (recheck) => (admin ? api.adminAds.readiness(id, recheck) : api.ads.readiness(id, recheck))
  const [res, reload, set] = useLoad(() => ask(false), [id, admin])
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  async function recheck() {
    setBusy(true)
    setErr('')
    try {
      const r = await ask(true)
      set(r)
      onState?.(r.state)
    } catch (e) {
      setErr(errText(e))
    } finally {
      setBusy(false)
    }
  }

  if (res.state === 'loading') return <Skeleton.List rows={2} />
  if (res.state === 'error') return <ErrorState title={t('Could not check the member bot')} error={res.error} onRetry={reload} />
  const r = res.data
  return (
    <div className="mb-panel">
      {r.state === 'covered' ? (
        <Notice tone="ok">{t('A member bot is admin in this channel. The campaign can run.')}</Notice>
      ) : (
        <>
          <p className="mb-lead">{t('So that joins can be counted, make one of these bots an admin of your channel (invite-users permission only):')}</p>
          {r.bots.length > 0 ? (
            <ul className="mb-list">
              {r.bots.map((b) => (
                <li key={b.username} className="mb-row">
                  <span className="mb-who">
                    <Bot aria-hidden size={16} />
                    <bdi dir="ltr">@{b.username}</bdi>
                    <span className="muted small">{t('{n} channels', { n: n(b.chats) })}</span>
                  </span>
                  <LinkButton href={b.add_url} external size="sm" variant="secondary">{t('Add to channel')}</LinkButton>
                </li>
              ))}
            </ul>
          ) : (
            <p className="muted">{t('The list of member bots is not available right now. Try again in a moment.')}</p>
          )}
          {r.unavailable && <Notice tone="warn">{t('The member service did not answer; this is the last known state.')}</Notice>}
        </>
      )}
      {err && <Notice tone="error">{err}</Notice>}
      <Button size="sm" variant="secondary" icon={RefreshCw} loading={busy} onClick={() => void recheck()}>{t('Check again')}</Button>
    </div>
  )
}
