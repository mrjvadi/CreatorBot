import type { AdsSettings, PlatformMode } from '../../../api'
import { useT } from '../../../i18n'
import { Link, n } from '../../../lib'
import { Card, CardHeader } from '../../../ui'
import '../../../styles/pages/advertise.css'

/** Which bots carry the platform's own membership buttons. */
export function PlatformButtonsCard({ value, onChange, counts }: { value: PlatformMode; onChange: (v: PlatformMode) => void; counts: AdsSettings }) {
  const { t } = useT()
  const free = counts.free_bots ?? 0
  const paid = counts.paid_bots ?? 0
  const opts: [PlatformMode, string, string, number][] = [
    ['free', t('Free bots'), t('Each free bot carries its own number; paid bots carry none.'), free],
    ['all', t('All bots'), t('Paid bots carry at least one too. A free bot set to 0 stays at 0.'), free + paid],
    ['off', t('No bot'), t('The platform’s buttons are removed from every bot.'), free + paid],
  ]
  return (
    <Card>
      <CardHeader title={t('Platform membership buttons on bots')} lead={t('Which bots carry the platform’s own buttons. Slots an owner offers for sale and banner ads are not changed.')} />
      <fieldset className="kind-pick">
        <legend className="muted small">{t('{free} free and {paid} paid bots are known to the ads service.', { free: n(free), paid: n(paid) })}</legend>
        <div className="kind-opts">
          {opts.map(([k, label, hint, affected]) => (
            <button key={k} type="button" className={'kind-opt' + (value === k ? ' on' : '')} aria-pressed={value === k} onClick={() => onChange(k)}>
              <strong>{label}</strong>
              <span>{hint}</span>
              <span>{t('Bots affected: {n}', { n: n(affected) })}</span>
            </button>
          ))}
        </div>
      </fieldset>
      <p className="muted small">{t('Bots pick up the change within a few minutes.')}</p>
      <p className="small">
        <Link to="/admin/ads/reports">{t('Reports of the platform’s buttons')}</Link>
      </p>
    </Card>
  )
}
