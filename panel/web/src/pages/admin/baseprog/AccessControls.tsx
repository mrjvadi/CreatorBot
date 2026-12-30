import { useState } from 'react'
import { SearchCheck } from 'lucide-react'
import { baseProgAccess, type ServiceAccess } from '../../../baseProgAccessApi'
import { useT } from '../../../i18n'
import { Button, Confirm, DateText, Notice, StatusChip, Switch } from '../../../ui'
import { useFail } from '../shared'

type Props = { service: ServiceAccess; canEdit: boolean; onChange: () => void }

// The two switches of one service, whether it can be switched on, and the check.
export function AccessControls({ service: s, canEdit, onChange }: Props) {
  const { t } = useT()
  const fail = useFail()
  const [busy, setBusy] = useState<'save' | 'check' | ''>('')
  const [confirming, setConfirming] = useState(false)
  const on = s.private || s.public
  // Only going on can be refused; what is off and blocked says why. The reason
  // is written once, above the switches.
  const why = s.blocked || (s.documented ? '' : s.public_blocked)
  const stuck = (isOn: boolean, reason: string) => (isOn || !reason ? '' : reason === why ? t('Cannot be switched on, for the reason above.') : reason)

  async function run(kind: 'save' | 'check', fn: () => Promise<unknown>) {
    setBusy(kind)
    try {
      await fn()
      onChange()
    } catch (e) {
      fail(e)
    } finally {
      setBusy('')
      setConfirming(false)
    }
  }
  const save = (next: { private: boolean; public: boolean }) => void run('save', () => baseProgAccess.set(s.name, next))
  const locked = !canEdit || s.unread || busy !== ''
  const privateStuck = stuck(s.private, s.blocked)
  const publicStuck = stuck(s.public, s.public_blocked)
  return (
    <div className="bp-access">
      <div className="bp-state">
        {s.blocked
          ? <StatusChip tone="danger">{t('Cannot be switched on')}</StatusChip>
          : <StatusChip tone="ok">{t('Can be switched on')}</StatusChip>}
        {why && !(on && s.blocked) && <span className="bp-why">{why}</span>}
      </div>
      {on && s.blocked && <Notice tone="warn">{t('It is on, but has a problem: {reason}', { reason: s.blocked })}</Notice>}
      {s.unread && <Notice tone="warn">{t('The current setting could not be read.')}</Notice>}
      <div>
        <Switch label={t('Private (only me)')} disabled={locked || !!privateStuck} checked={s.private}
          hint={privateStuck || t(s.public ? 'Public is on, so you have it anyway.' : 'Only platform admins see it and can call it.')}
          onChange={(v) => save({ private: v, public: s.public })} />
        <Switch label={t('Public (customers)')} disabled={locked || !!publicStuck} checked={s.public}
          hint={publicStuck || t('Every customer, and the keys in their bots.')}
          onChange={(v) => (v ? save({ private: s.private, public: true }) : setConfirming(true))} />
      </div>
      <div className="bp-check">
        {s.checkable ? (
          <>
            {canEdit && <Button size="sm" variant="secondary" icon={SearchCheck} loading={busy === 'check'} disabled={busy !== '' || s.instances === 0}
              onClick={() => void run('check', () => baseProgAccess.check(s.name))}>{t('Check it')}</Button>}
            <span className="muted small">
              {s.check
                ? <>{t(s.check.ok ? 'Last check passed' : 'Last check failed')} · <DateText iso={s.check.at} /></>
                : t('Not checked yet')}
            </span>
          </>
        ) : <span className="muted small">{t('Not checked automatically')}</span>}
      </div>
      <Confirm open={confirming} title={t('Turn public off for {name}?', { name: s.title })}
        body={t('Customers will no longer see this service.')}
        consequence={t('Bots that use its keys lose the value and show their fallback.')}
        confirmLabel={t('Turn it off')} busy={busy === 'save'}
        onConfirm={() => save({ private: s.private, public: false })} onClose={() => setConfirming(false)} />
    </div>
  )
}
