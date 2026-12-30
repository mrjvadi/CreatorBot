// The forced-join locks of a bot.

import { useEffect, useState } from 'react'
import { Plus } from 'lucide-react'
import type { Call } from '../api'
import { useT } from '../i18n'
import { describe, Link, n, useLoad } from '../lib'
import { createReportApi } from '../report'
import { Confirm, Empty, Notice, PageHead, Skeleton, useToast } from '../ui'
import { createLocksApi, type Lock, type LockCheck, type LocksApi } from './api'
import { AddDialog, EditDialog } from './LockDialogs'
import { LockRow, type Check } from './LockRow'
import { PlainDialog } from './PlainDialogs'
import type { LocksVariant } from './variant'

/** The live "is the bot an admin there" check, run when the list appears. */
function useChecks(api: LocksApi, locks: Lock[]) {
  const [checks, setChecks] = useState<Record<number, Check>>({})
  async function check(id: number) {
    setChecks((c) => ({ ...c, [id]: 'loading' }))
    try {
      const r = await api.checkLock(id)
      setChecks((c) => ({ ...c, [id]: r }))
    } catch {
      setChecks((c) => ({ ...c, [id]: { ok: false, result: 'unavailable', has_link: true } }))
    }
  }
  const ids = locks.map((l) => l.id).join()
  useEffect(() => {
    locks.forEach((l) => void check(l.id))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ids])
  return { checks, check }
}

export function LocksPage({ call, variant }: { call: Call; variant?: LocksVariant }) {
  const { t } = useT()
  const toast = useToast()
  const api = createLocksApi(call)
  const reports = createReportApi(call)
  const [list, reload] = useLoad(() => api.locks(), [])
  const [adding, setAdding] = useState(false)
  const [editing, setEditing] = useState<Lock | null>(null)
  const [removing, setRemoving] = useState<Lock | null>(null)
  const locks = list.state === 'ok' ? list.data.items : []
  const { checks, check } = useChecks(api, locks)
  const off = list.state === 'ok' && list.data.off
  const bad = locks.filter((l) => l.active && typeof checks[l.id] === 'object' && !(checks[l.id] as LockCheck).ok)
  const fail = (e: unknown) => toast('error', t(describe(e)))
  const add = (
    <button type="button" onClick={() => setAdding(true)}>
      <Plus /> {t('Add a channel')}
    </button>
  )
  return (
    <>
      <PageHead title={t(variant?.title ?? 'Locks')} sub={t(variant?.sub ?? 'People must join these channels before they go on.')}>
        {add}
      </PageHead>
      {off && (
        <Notice kind="warn">
          {t('The channel lock is switched off: nobody is asked to join.')} <Link to="/features">{t('Features')}</Link>
        </Notice>
      )}
      {!off && bad.length > 0 && <Notice kind="warn">{t(variant?.unchecked ?? 'The bot is not an admin in {n} channel. Until it is, people see “cannot check” and nobody gets through.', { n: n(bad.length) })}</Notice>}
      {variant?.top}
      {list.state === 'loading' && <Skeleton rows={3} />}
      {list.state === 'error' && (
        <Notice kind="error" retry={reload}>
          {t(list.error)}
        </Notice>
      )}
      {list.state === 'ok' && locks.length === 0 && (
        <Empty title={t('No channel lock')}>
          <p className="muted small">{t('Without a lock everybody passes straight on.')}</p>
          {add}
        </Empty>
      )}
      {locks.length > 0 && (
        <div className="card pad-0">
          {locks.map((l) => (
            <LockRow
              key={l.id}
              lock={l}
              check={checks[l.id]}
              okText={variant?.verdictOk}
              badText={variant?.verdictBad}
              meta={variant?.meta?.(l)}
              onToggle={(active) => void api.patchLock(l.id, { active }).then(reload, fail)}
              onCheck={() => void check(l.id)}
              onEdit={() => setEditing(l)}
              onRemove={() => setRemoving(l)}
            />
          ))}
        </div>
      )}
      {variant && (adding || editing) && (
        <PlainDialog
          api={api}
          variant={variant}
          lock={editing ?? undefined}
          onClose={() => { setAdding(false); setEditing(null) }}
          onDone={() => { setAdding(false); setEditing(null); reload() }}
        />
      )}
      {!variant && adding && <AddDialog api={api} call={call} onClose={() => setAdding(false)} onDone={() => { setAdding(false); reload() }} />}
      {!variant && editing && <EditDialog api={api} reports={reports} lock={editing} onClose={() => setEditing(null)} onDone={() => { setEditing(null); reload() }} />}
      <Confirm
        open={removing !== null}
        title={t('Remove this lock?')}
        body={t('People will no longer have to join this channel. Its reports are kept.')}
        confirmLabel={t('Remove the lock')}
        onClose={() => setRemoving(null)}
        onConfirm={() => {
          const l = removing
          setRemoving(null)
          if (l) api.deleteLock(l.id).then(reload, fail)
        }}
      />
    </>
  )
}
