import { useState } from 'react'
import { AlertTriangle, CheckCircle2, Loader2, Megaphone, Unplug } from 'lucide-react'
import { useT } from '../i18n'
import { describe, n, useLoad, when } from '../lib'
import { Confirm, Empty, Notice, Skeleton, useToast } from '../ui'
import type { Call } from '../api'
import type { MemberLink } from '../memberbot/api'
import { ActiveAds } from './ActiveAds'
import { promoApi } from './api'
import { adLinkProblem } from './errors'
import { MaxField } from './MaxField'

/**
 * «تبلیغات»: the ad bots connected to this bot, how many ad buttons are on
 * now, and the most this bot may show at once. The connection itself is made
 * from the ad bot's own panel, so this section only lists and disconnects.
 * canManage may disconnect; canSetMax (default: canManage) may change the cap.
 */
export function PromoAds({ call, canManage, canSetMax = canManage }: { call: Call; canManage: boolean; canSetMax?: boolean }) {
  const { t } = useT()
  const toast = useToast()
  const api = promoApi(call)
  const [links, reloadLinks] = useLoad(() => api.links(), [])
  const [state, reloadState, setState] = useLoad(() => api.state(), [])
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
      reloadLinks()
      reloadState()
    }
  }

  return (
    <section className="card" aria-labelledby="promo-ads-h">
      <h2 id="promo-ads-h">
        <Megaphone /> {t('Ads')}
      </h2>
      <p className="muted small">{t('An ad bot adds join buttons to this bot at the days and hours you choose there. Your own locks always come first.')}</p>
      <Links list={links} reload={reloadLinks} canManage={canManage} busy={busy} onRemove={setRemoving} />
      {state.state === 'loading' && <Skeleton rows={2} />}
      {state.state === 'error' && (
        <Notice kind="error" retry={reloadState}>
          {t(state.error)}
        </Notice>
      )}
      {state.state === 'ok' && !state.data.enabled && <Notice kind="warn">{t('This bot is running without the platform bus, so no ad bot can be asked and no ads are shown.')}</Notice>}
      {state.state === 'ok' && state.data.enabled && (
        <>
          <p className="lead">{t('Right now {n} ad buttons are on', { n: n(state.data.active.length) })}</p>
          <ActiveAds ads={state.data.active} />
        </>
      )}
      {state.state === 'ok' && <MaxField value={state.data.max} canManage={canSetMax} save={async (max) => { const s = await api.setMax(max); setState(s); return s }} />}
      <Confirm
        open={removing !== null}
        title={t('Disconnect the ad bot?')}
        body={t('Its ad buttons disappear from this bot at once. Nothing else changes.')}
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

type LinksProps = {
  list: ReturnType<typeof useLoad<MemberLink[]>>[0]
  reload: () => void
  canManage: boolean
  busy: string
  onRemove: (l: MemberLink) => void
}

function Links({ list, reload, canManage, busy, onRemove }: LinksProps) {
  const { t } = useT()
  if (list.state === 'loading') return <Skeleton rows={2} />
  if (list.state === 'error') {
    return (
      <Notice kind="error" retry={reload}>
        {t(list.error)}
      </Notice>
    )
  }
  if (list.data.length === 0) {
    return (
      <Empty title={t('No ad bot is connected')} icon={Megaphone}>
        <p className="muted small">{t('To connect one, open the ad bot’s panel and connect this bot from there.')}</p>
      </Empty>
    )
  }
  return (
    <div className="card-grid card-grid--2">
      {list.data.map((l) => {
        const problem = adLinkProblem(l.last_error)
        const ok = l.connected && !problem
        return (
          <div key={l.address} className="code-row">
            <span className={'row-ico' + (ok ? ' ok' : ' warn')} aria-hidden>
              {ok ? <CheckCircle2 /> : <AlertTriangle />}
            </span>
            <div className="grow">
              <div className="title">{l.username ? <bdi dir="ltr">@{l.username}</bdi> : l.label || t('Ad bot')}</div>
              <div className="meta">
                <span>{t('Last plan pulled {when}', { when: when(l.last_seen_at) })}</span>
                {problem && <span className="pill warn">{t(problem)}</span>}
              </div>
            </div>
            {canManage && (
              <button type="button" className="danger icon" title={t('Disconnect')} aria-label={t('Disconnect')} disabled={busy === l.address} onClick={() => onRemove(l)}>
                {busy === l.address ? <Loader2 className="spin" /> : <Unplug />}
              </button>
            )}
          </div>
        )
      })}
    </div>
  )
}
