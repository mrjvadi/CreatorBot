// One lock in the list: what it points at, whether it can be checked, and its
// actions.

import { AlertTriangle, CheckCircle2, Loader2, Megaphone, Pencil, RefreshCw, Trash2 } from 'lucide-react'
import type { ReactNode } from 'react'
import { useT } from '../i18n'
import { Switch } from '../ui'
import type { Lock, LockCheck } from './api'

export type Check = LockCheck | 'loading'

type Props = { lock: Lock; check?: Check; onToggle: (on: boolean) => void; onCheck: () => void; onEdit: () => void; onRemove: () => void; okText?: string; badText?: string; meta?: ReactNode }

function Verdict({ check, okText = 'Bot is admin', badText }: { check?: Check; okText?: string; badText?: string }) {
  const { t } = useT()
  if (check === 'loading' || check === undefined) {
    return (
      <span className="pill">
        <Loader2 className="spin" /> {t('Checking…')}
      </span>
    )
  }
  if (check.ok) {
    return (
      <span className="pill ok">
        <CheckCircle2 /> {t(okText)}
      </span>
    )
  }
  return (
    <span className="pill warn" title={t(badText ?? 'check.' + check.result)}>
      <AlertTriangle /> {t(badText ?? 'check.' + check.result)}
    </span>
  )
}

export function LockRow({ lock, check, onToggle, onCheck, onEdit, onRemove, okText, badText, meta }: Props) {
  const { t } = useT()
  const tone = !lock.active ? '' : check && check !== 'loading' && !check.ok ? ' warn' : ' ok'
  return (
    <div className="code-row">
      <span className={'row-ico' + tone} aria-hidden>
        <Megaphone />
      </span>
      <div className="grow">
        <div className="title">{lock.title || lock.chat_id}</div>
        <div className="meta">
          <Verdict check={check} okText={okText} badText={badText} />
          {!lock.url && <span className="pill warn">{t('No join link')}</span>}
          {!lock.active && <span className="pill">{t('Off')}</span>}
          <bdi dir="ltr">{lock.chat_id}</bdi>
          {meta}
        </div>
      </div>
      <div className="g-act row-actions">
        <Switch compact label={t('Active')} checked={lock.active} onChange={onToggle} />
        <span className="sep" aria-hidden />
        <button type="button" className="ghost icon" title={t('Check again')} aria-label={t('Check again')} onClick={onCheck}>
          <RefreshCw />
        </button>
        <button type="button" className="ghost icon" title={t('Edit')} aria-label={t('Edit')} onClick={onEdit}>
          <Pencil />
        </button>
        <button type="button" className="danger icon" title={t('Delete')} aria-label={t('Delete')} onClick={onRemove}>
          <Trash2 />
        </button>
      </div>
    </div>
  )
}
