import { useState } from 'react'
import { AlertTriangle, CheckCircle2, Loader2, Unplug, UsersRound } from 'lucide-react'
import { useT } from '../i18n'
import { describe, useLoad, when } from '../lib'
import { Confirm, Empty, Notice, Skeleton, useToast } from '../ui'
import type { Call } from '../api'
import { memberbotApi, type MemberLink } from './api'
import { linkProblem } from './errors'

/**
 * «ربات ممبر»: the member bots connected to this bot, and how to connect one.
 * The connection itself is made from the member bot's own panel (its owner's
 * browser writes the key here), so this section only lists and disconnects.
 */
export function MemberBots({ call, canManage }: { call: Call; canManage: boolean }) {
  const { t } = useT()
  const toast = useToast()
  const api = memberbotApi(call)
  const [list, reload] = useLoad(() => api.links(), [])
  const [removing, setRemoving] = useState<MemberLink | null>(null)
  const [busy, setBusy] = useState('')

  async function disconnect(l: MemberLink) {
    setBusy(l.address)
    try {
      await api.unlink(l.address)
      toast('ok', t('Disconnected'))
    } catch (e) {
      toast('error', t(describe(e)))
    } finally {
      setBusy('')
      reload()
    }
  }

  return (
    <section className="card" aria-labelledby="member-bots-h">
      <h2 id="member-bots-h">
        <UsersRound /> {t('Member bot')}
      </h2>
      <p className="muted small">{t('A member bot checks who is in your channels, so this bot does not have to be an admin in each one.')}</p>
      {list.state === 'loading' && <Skeleton rows={2} />}
      {list.state === 'error' && (
        <Notice kind="error" retry={reload}>
          {t(list.error)}
        </Notice>
      )}
      {list.state === 'ok' && list.data.length === 0 && (
        <Empty title={t('No member bot is connected')} icon={UsersRound}>
          <p className="muted small">{t('To connect one, open the member bot’s panel and connect this bot from there.')}</p>
        </Empty>
      )}
      {list.state === 'ok' && list.data.length > 0 && (
        <div className="card-grid card-grid--2">
          {list.data.map((l) => {
          const problem = linkProblem(l.last_error)
          return (
            <div key={l.address} className="code-row">
              <span className={'row-ico' + (l.connected && !problem ? ' ok' : ' warn')} aria-hidden>
                {l.connected && !problem ? <CheckCircle2 /> : <AlertTriangle />}
              </span>
              <div className="grow">
                <div className="title">{l.username ? <bdi dir="ltr">@{l.username}</bdi> : l.label || t('Member bot')}</div>
                <div className="meta">
                  <span>{t('Last seen {when}', { when: when(l.last_seen_at) })}</span>
                  {problem && <span className="pill warn">{t(problem)}</span>}
                </div>
              </div>
              {canManage && (
                <button type="button" className="danger icon" title={t('Disconnect')} aria-label={t('Disconnect')} disabled={busy === l.address} onClick={() => setRemoving(l)}>
                  {busy === l.address ? <Loader2 className="spin" /> : <Unplug />}
                </button>
              )}
            </div>
          )
          })}
        </div>
      )}
      <Confirm
        open={removing !== null}
        title={t('Disconnect the member bot?')}
        body={t('This bot goes back to checking channels by itself, so it must be an admin in each locked channel. Locks you already saved keep working.')}
        confirmLabel={t('Disconnect')}
        onClose={() => setRemoving(null)}
        onConfirm={() => {
          const l = removing
          setRemoving(null)
          if (l) void disconnect(l)
        }}
      />
    </section>
  )
}
